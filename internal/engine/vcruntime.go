package engine

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/Omniatek-fr/omnitalon/internal/engine/llamacpp"
	"github.com/Omniatek-fr/omnitalon/internal/fault"
)

// runtimeFile is a library taken from the pinned archive: its path inside the archive, its size and its digest.
type runtimeFile struct {
	Name, Path string
	Size       int64
	SHA256     string
}

type runtimeSet struct {
	Archive Asset
	Files   []runtimeFile
}

// vcRuntime is the Microsoft Visual C++ runtime that llama.cpp needs on Windows: the msvc-runtime wheel 14.51.36231 on
// PyPI, a zip that holds the three DLLs as Microsoft signed them.
var vcRuntime = runtimeSet{
	Archive: Asset{
		Name:   "msvc_runtime-14.51.36231-cp314-cp314-win_amd64.whl",
		URL:    "https://files.pythonhosted.org/packages/57/99/0571bb13baed5596b7b941254a51ed1bb70fa81e6f8d2bac25b104a84aa3/msvc_runtime-14.51.36231-cp314-cp314-win_amd64.whl",
		SHA256: "55a017355394fa78f87dbab6967cf2131398671ca0a77f8c97dadfc6c6f3de38",
		Size:   2110765,
	},
	Files: []runtimeFile{
		{"msvcp140.dll", "msvc_runtime-14.51.36231.data/data/Scripts/msvcp140.dll", 643512, "7c26614e1d733892c2deac7e245ce115504b1d80592dd0a01b08e3e5a55f89ca"},
		{"vcruntime140.dll", "msvc_runtime-14.51.36231.data/data/Scripts/vcruntime140.dll", 178616, "d1f4225df2cd877dbf130d5668a021dce3f94118455ff5ec952061c30afc9ce7"},
		{"vcruntime140_1.dll", "msvc_runtime-14.51.36231.data/data/Scripts/vcruntime140_1.dll", 50112, "a7146c08f89fe5b04541ab507cdb59ff7b44534d4ba3c668a426c6450a03434e"},
	},
}

// The two Windows calls, replaced in tests. runtimeWanted tells whether the system folder lacks a recent runtime;
// verifySigned checks the Authenticode signature and the signer of one file.
var (
	runtimeWanted = systemNeedsRuntime
	verifySigned  = verifyMicrosoftSignature
)

// A program built with the 14.40 tools or later can crash with an older runtime.
const minRuntimeMajor, minRuntimeMinor = 14, 40

type fileVersion struct{ Major, Minor int }

// runtimeNeeded reports whether one of the libraries is missing, older than 14.40, or has a version that cannot be read.
func runtimeNeeded(read func(name string) (fileVersion, error)) bool {
	for _, f := range vcRuntime.Files {
		v, err := read(f.Name)
		if err != nil || v.Major < minRuntimeMajor || (v.Major == minRuntimeMajor && v.Minor < minRuntimeMinor) {
			return true
		}
	}
	return false
}

// runtimeFailure is the fault when the libraries cannot be provided: it names what is missing and carries the link of the
// Microsoft installer, which is the way out.
func runtimeFailure(cause error) error {
	var f *fault.Fault
	if errors.Is(cause, context.Canceled) || errors.Is(cause, context.DeadlineExceeded) {
		return cause
	}
	if diskFull(cause) {
		return writeFault(cause, vcRuntime.Archive.Name)
	}
	if errors.As(cause, &f) && f.Code != "engine.download" {
		return cause // no network, disk full: the user's fix is another one
	}
	return fault.New("engine.vcruntime", cause, "files", "msvcp140.dll, vcruntime140.dll, vcruntime140_1.dll", "url", llamacpp.VCRedistURL)
}

// prepareRuntime downloads the pinned archive and leaves the three checked libraries in dir (created here), signature
// included. It runs before the engine archive: a failure costs 2 MB and names the libraries.
func prepareRuntime(ctx context.Context, root, dir string) error {
	archive := filepath.Join(root, "downloads", vcRuntime.Archive.Name)
	defer os.Remove(filepath.Dir(archive)) // only when empty
	if err := download(ctx, vcRuntime.Archive, archive, nil); err != nil {
		return runtimeFailure(err)
	}
	defer os.Remove(archive)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return runtimeFailure(err)
	}
	if err := extractRuntime(archive, dir, vcRuntime.Files, verifySigned); err != nil {
		return runtimeFailure(err)
	}
	return nil
}

// placeRuntime copies the checked libraries from src into dst, each through a temporary name.
func placeRuntime(ctx context.Context, src, dst string) error {
	for _, f := range vcRuntime.Files {
		b, err := os.ReadFile(filepath.Join(src, f.Name))
		if err != nil {
			return err
		}
		tmp := filepath.Join(dst, f.Name+".tmp")
		if err := os.WriteFile(tmp, b, 0o644); err != nil {
			return err
		}
		if err := retry(ctx, "placing "+f.Name, func() error { return os.Rename(tmp, filepath.Join(dst, f.Name)) }); err != nil {
			os.Remove(tmp)
			return err
		}
	}
	return nil
}

// completeRuntime adds the libraries to an engine that is valid except for them, without downloading the engine again:
// the files are placed next to llama-server, then the marker is replaced in one rename.
func completeRuntime(ctx context.Context, folder, server, digest, src string) (string, bool) {
	var m marker
	b, err := os.ReadFile(filepath.Join(folder, markerName))
	if err != nil || json.Unmarshal(b, &m) != nil || m.SHA256 != digest {
		return "", false
	}
	dir := filepath.Dir(server)
	if err := placeRuntime(ctx, src, dir); err != nil {
		return "", false
	}
	for _, f := range vcRuntime.Files {
		m.Files[runtimeKey(folder, server, f.Name)] = f.Size
	}
	if b, err = json.Marshal(m); err != nil {
		return "", false
	}
	tmp := filepath.Join(folder, markerName+".tmp")
	err = os.WriteFile(tmp, b, 0o644)
	if err == nil {
		err = retry(ctx, "updating the marker", func() error { return os.Rename(tmp, filepath.Join(folder, markerName)) })
	}
	if err != nil {
		os.Remove(tmp)
		return "", false
	}
	return installed(folder, digest, true)
}

// runtimeKey is the name of a library in the marker: its path under the engine folder.
func runtimeKey(folder, server, name string) string {
	rel, err := filepath.Rel(folder, filepath.Dir(server))
	if err != nil {
		rel = "."
	}
	return filepath.ToSlash(filepath.Join(rel, name))
}

// extractRuntime reads exactly the listed files from a zip. Every size and digest is checked in memory before the first
// write; each written file is then passed to verify. Any refusal removes what was written.
func extractRuntime(archive, dir string, files []runtimeFile, verify func(path string) error) error {
	zr, err := zip.OpenReader(archive)
	if err != nil {
		return err
	}
	defer zr.Close()
	bodies := make([][]byte, len(files))
	for i, f := range files {
		var entry *zip.File
		for _, e := range zr.File {
			if e.Name == f.Path {
				entry = e
				break
			}
		}
		if entry == nil {
			return fmt.Errorf("%s is missing from the archive", f.Name)
		}
		rc, err := entry.Open()
		if err != nil {
			return err
		}
		b, err := io.ReadAll(io.LimitReader(rc, f.Size+1))
		rc.Close()
		if err != nil {
			return err
		}
		sum := sha256.Sum256(b)
		if int64(len(b)) != f.Size || hex.EncodeToString(sum[:]) != f.SHA256 {
			return fmt.Errorf("%s does not have the expected size or digest", f.Name)
		}
		bodies[i] = b
	}
	var written []string
	undo := func() {
		for _, p := range written {
			os.Remove(p)
		}
	}
	for i, f := range files {
		p := filepath.Join(dir, f.Name)
		written = append(written, p)
		if err := os.WriteFile(p, bodies[i], 0o644); err != nil {
			undo()
			return err
		}
		if err := verify(p); err != nil {
			undo()
			return fmt.Errorf("%s : %w", f.Name, err)
		}
	}
	return nil
}
