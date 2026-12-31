package engine

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/Omniatek-fr/omnitalon/internal/engine/fetch"
	"github.com/Omniatek-fr/omnitalon/internal/engine/llamacpp"
	"github.com/Omniatek-fr/omnitalon/internal/engine/proto"
	"github.com/Omniatek-fr/omnitalon/internal/fault"
)

const (
	rootName   = "omnitalon-engine"
	ownerName  = ".omnitalon-owner"
	ownerText  = "Folder created by Omnitalon. Everything in it can be removed by Omnitalon.\n"
	markerName = ".omnitalon-install.json"

	// legacyFolder is the single engine folder of the first program version; it is removed when it holds our marker.
	legacyFolder = "engine"
)

// Installed is an engine variant in place on this PC.
type Installed struct {
	Variant Variant
	Server  string // path of llama-server
	// NoCoopMat: this Vulkan engine gave an empty or wrong text until cooperative matrices were turned off. Every start
	// of this folder then sets GGML_VK_DISABLE_COOPMAT=1 (llamacpp.Env reads the same fact from the folder).
	NoCoopMat bool
}

// Root returns the folder under dir where everything Omnitalon installs lives.
func Root(dir string) string { return filepath.Join(dir, rootName) }

// folderName is the folder of a variant under the root. Variants live side by side and are repaired one by one,
// except the two of a Mac: they are the same files.
func folderName(v Variant) string {
	if v == CPU && runtime.GOOS == "darwin" {
		v = Metal
	}
	return "engine-" + Build + "-" + string(v)
}

// Install downloads, checks and extracts the pinned llama.cpp (processor variant) and the tiny model under
// dir/omnitalon-engine. It returns the path of llama-server and of the model.
func Install(ctx context.Context, dir string) (server, model string, err error) {
	in, err := InstallVariant(ctx, dir, CPU, nil)
	if err != nil {
		return "", "", err
	}
	model, err = InstallTiny(ctx, dir)
	return in.Server, model, err
}

// InstallTiny downloads the model that Prove runs, beside the engines, and returns its path.
func InstallTiny(ctx context.Context, dir string) (string, error) {
	root, err := ownRoot(dir)
	if err != nil {
		return "", err
	}
	path := filepath.Join(root, "models", TinyModel.Name)
	return path, download(ctx, TinyModel, path, nil)
}

// ToDownload is the size of what InstallVariant would fetch: 0 for a variant in place.
func ToDownload(dir string, v Variant) int64 {
	list, err := Archives(v)
	if err != nil {
		return 0
	}
	if _, ok := installed(filepath.Join(Root(dir), folderName(v)), digestOf(list), false); ok {
		return 0
	}
	var n int64
	for _, a := range list {
		n += a.Size
	}
	return n
}

var buildFolder = regexp.MustCompile(`^engine-b[0-9]+-[a-z0-9]+$`)

// Purge removes the engines of the other builds. The caller is the only program that runs. An engine that a program still
// holds stays until the next call.
func Purge(dir string) error {
	root := Root(dir)
	if b, err := os.ReadFile(filepath.Join(root, ownerName)); err != nil || string(b) != ownerText {
		return nil
	}
	entries, err := os.ReadDir(root)
	errs := []error{err}
	for _, e := range entries {
		if e.IsDir() && buildFolder.MatchString(e.Name()) && !strings.HasPrefix(e.Name(), "engine-"+Build+"-") {
			errs = append(errs, os.RemoveAll(filepath.Join(root, e.Name())))
		}
	}
	return errors.Join(errs...)
}

// InstallVariant downloads, checks and extracts the archives of a variant into its own folder under
// dir/omnitalon-engine, and returns the engine in place. An install already in place is reused when its marker holds the
// expected digest and every extracted file is still there with its size; a damaged one is repaired without touching the
// other variants. On a Windows without a recent Visual C++ runtime, the three libraries are added next to llama-server
// after checking their digests and their Microsoft signature. Nothing outside the folder Omnitalon created is touched.
// p receives the bytes of every archive together. Errors that the interface translates are *fault.Fault.
func InstallVariant(ctx context.Context, dir string, v Variant, p fetch.Progress) (Installed, error) {
	if f := CheckMac(); f != nil {
		return Installed{}, f
	}
	list, err := Archives(v)
	if err != nil {
		return Installed{}, err
	}
	if f := CheckGlibc(v); f != nil {
		return Installed{}, f
	}
	return installVariant(ctx, dir, v, list, p)
}

func installVariant(ctx context.Context, dir string, v Variant, list []Asset, p fetch.Progress) (Installed, error) {
	root, err := ownRoot(dir)
	if err != nil {
		return Installed{}, err
	}
	if err := removeLegacy(ctx, root); err != nil {
		return Installed{}, err
	}
	server, err := installEngine(ctx, root, folderName(v), list, p)
	if err != nil {
		return Installed{}, err
	}
	return Installed{Variant: v, Server: server, NoCoopMat: llamacpp.NoCoopMat(server)}, nil
}

// ownRoot returns dir/omnitalon-engine, created with its ownership file first. An existing folder without that file is
// refused and left alone.
func ownRoot(dir string) (string, error) {
	root := Root(dir)
	owner := filepath.Join(root, ownerName)
	fi, err := os.Lstat(root)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return "", err
		}
		if err := os.Mkdir(root, 0o755); err != nil {
			return "", err
		}
	case err != nil:
		return "", err
	case !fi.IsDir():
		return "", foreign(root)
	default:
		if b, err := os.ReadFile(owner); err == nil && string(b) == ownerText {
			return root, nil
		}
		if entries, err := os.ReadDir(root); err != nil || len(entries) > 0 {
			return "", foreign(root)
		}
	}
	if err := os.WriteFile(owner, []byte(ownerText), 0o644); err != nil {
		return "", err
	}
	return root, nil
}

func foreign(root string) error {
	return fmt.Errorf("the folder %s exists and was not created by Omnitalon: choose an empty or dedicated folder", root)
}

// httpClient carries every download; tests replace it.
var httpClient = &http.Client{}

// download fetches one asset and turns the failures that the interface translates into faults: no network, disk full,
// or any other download failure. A cancelled context is returned as it is.
func download(ctx context.Context, a Asset, dest string, p fetch.Progress) error {
	err := fetch.Download(ctx, httpClient, a.URL, nil, dest, proto.File{Path: a.Name, Size: a.Size, SHA256: a.SHA256}, p)
	if err == nil || ctx.Err() != nil {
		return err
	}
	switch {
	case diskFull(err):
		return fault.New("disk.full", err, "file", a.Name)
	case offline(err):
		return fault.New("net.offline", err)
	}
	return fault.New("engine.download", err, "file", a.Name)
}

// writeFault turns a failure to write on the disk into the fault the interface translates (disk full); any other error,
// and a cancelled context, stay as they are.
func writeFault(err error, file string) error {
	if err != nil && diskFull(err) {
		return fault.New("disk.full", err, "file", file)
	}
	return err
}

// offline tells whether a download failed before any server answered: no route, no name resolution, no connection.
func offline(err error) bool {
	var dns *net.DNSError
	var op *net.OpError
	return errors.As(err, &dns) || (errors.As(err, &op) && op.Op == "dial")
}

// retry runs fn up to 10 times, 200 ms apart: an antivirus scanning a fresh folder makes Windows refuse a rename or a removal.
func retry(ctx context.Context, what string, fn func() error) error {
	var err error
	for i := 0; i < 10; i++ {
		if err = fn(); err == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
	return fmt.Errorf("%s failed: %w (an antivirus or another program may be using the folder; try again)", what, err)
}

// removeAll removes a path, trying again like the renames.
func removeAll(ctx context.Context, path string) error {
	return retry(ctx, "removing "+filepath.Base(path), func() error { return os.RemoveAll(path) })
}

// marker is written last in a variant folder. It records every extracted file with its size. SHA256 is the digest of
// the archives together.
type marker struct {
	SHA256 string           `json:"sha256"`
	Files  map[string]int64 `json:"files"`
}

// digestOf is one digest for a list of archives: any change of the list changes it.
func digestOf(list []Asset) string {
	h := sha256.New()
	for _, a := range list {
		h.Write([]byte(a.SHA256 + "\n"))
	}
	return hex.EncodeToString(h.Sum(nil))
}

// removeLegacy removes the folder of the first program version (engine, its staging folder and its old folders) under
// the root: all of them were made by this program. The folder `engine` goes only when it holds our marker.
func removeLegacy(ctx context.Context, root string) error {
	entries, err := os.ReadDir(root)
	if err != nil {
		return err
	}
	for _, e := range entries {
		name := e.Name()
		switch {
		case name == legacyFolder:
			b, err := os.ReadFile(filepath.Join(root, name, markerName))
			var m marker
			if err != nil || json.Unmarshal(b, &m) != nil || len(m.Files) == 0 {
				continue
			}
		case name == legacyFolder+".partial", strings.HasPrefix(name, legacyFolder+".old-"):
		default:
			continue
		}
		// Best effort, like the .old-* folders: the old folder does not touch the new variant, and a program or an
		// antivirus that still holds it must not block the install. A cancel stops the call; the rest waits for the next one.
		if err := removeAll(ctx, filepath.Join(root, name)); ctx.Err() != nil {
			return err
		}
	}
	return nil
}

// installEngine leaves the engine of a variant in root/name. The archives are extracted next to it, together, and moved
// into place with the marker, so a program killed in the middle never leaves a folder that looks valid. An old folder is
// renamed aside before the new one takes its place, then removed; leftovers are cleaned at the next call.
func installEngine(ctx context.Context, root, name string, list []Asset, p fetch.Progress) (server string, err error) {
	final := filepath.Join(root, name)
	staging := final + ".partial"
	digest := digestOf(list)
	// Not Glob: it would read the brackets of a user's folder as a pattern, and find files outside root.
	entries, err := os.ReadDir(root)
	if err != nil {
		return "", err
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), name+".old-") {
			removeAll(ctx, filepath.Join(root, e.Name())) // best effort: still in use now, removed at a later call
		}
	}
	// A staging folder that stays would be extracted over, and its stale files recorded as valid.
	if err := removeAll(ctx, staging); err != nil {
		return "", err
	}
	// Whatever fails from here on (a download of a later archive, a full disk, a cancel), the staging folder goes with it.
	defer func() {
		if err != nil {
			removeAll(ctx, staging)
		}
	}()
	wantRuntime := runtimeWanted()
	if server, ok := installed(final, digest, wantRuntime); ok {
		return server, nil
	}
	// The libraries come first: a failure names them and costs 2 MB instead of hundreds.
	libs := filepath.Join(root, name+".runtime.partial")
	if wantRuntime {
		if err := removeAll(ctx, libs); err != nil {
			return "", err
		}
		defer removeAll(ctx, libs)
		if err := prepareRuntime(ctx, root, libs); err != nil {
			return "", err
		}
		// An engine valid except for the libraries is completed in place.
		if server, ok := installed(final, digest, false); ok {
			if server, ok := completeRuntime(ctx, final, server, digest, libs); ok {
				return server, nil
			}
		}
	}
	downloads := filepath.Join(root, "downloads")
	defer os.Remove(downloads) // only when empty
	var total, base int64
	for _, a := range list {
		total += a.Size
	}
	for _, a := range list {
		var each fetch.Progress
		if p != nil {
			b := base
			each = func(done, _ int64) { p(b+done, total) }
		}
		archive := filepath.Join(downloads, a.Name)
		if err := download(ctx, a, archive, each); err != nil {
			return "", err
		}
		err := fetch.Extract(archive, staging)
		os.Remove(archive) // one archive at a time on the disk
		if err != nil {
			return "", writeFault(err, a.Name)
		}
		base += a.Size
	}
	server, err = fetch.FindServer(staging)
	if err != nil {
		return "", err
	}
	if wantRuntime {
		// Before the marker, so the marker lists the libraries and a missing one is repaired like any other file.
		if err := placeRuntime(ctx, libs, filepath.Dir(server)); err != nil {
			return "", runtimeFailure(writeFault(err, name))
		}
	}
	if err := writeMarker(staging, digest); err != nil {
		return "", writeFault(err, markerName)
	}
	if _, err := os.Lstat(final); err == nil {
		aside := fmt.Sprintf("%s.old-%d", final, time.Now().UnixNano())
		if err := retry(ctx, "moving the previous engine aside", func() error { return os.Rename(final, aside) }); err != nil {
			return "", err
		}
		defer removeAll(ctx, aside)
	}
	if err := retry(ctx, "putting the engine in place", func() error { return os.Rename(staging, final) }); err != nil {
		return "", err
	}
	server, ok := installed(final, digest, wantRuntime)
	if !ok {
		return "", errors.New("the engine install is not valid after extraction")
	}
	return server, nil
}

func writeMarker(folder, digest string) error {
	m := marker{SHA256: digest, Files: map[string]int64{}}
	err := filepath.WalkDir(folder, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(folder, p)
		m.Files[filepath.ToSlash(rel)] = info.Size()
		return err
	})
	if err != nil {
		return err
	}
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(folder, markerName), b, 0o644)
}

// installed reports whether folder holds an engine installed from the archives with this digest, every file still there
// with the size it had after extraction.
func installed(folder, digest string, withRuntime bool) (string, bool) {
	b, err := os.ReadFile(filepath.Join(folder, markerName))
	if err != nil {
		return "", false
	}
	var m marker
	if json.Unmarshal(b, &m) != nil || m.SHA256 != digest || len(m.Files) == 0 {
		return "", false
	}
	for rel, size := range m.Files {
		info, err := os.Lstat(filepath.Join(folder, filepath.FromSlash(rel)))
		if err != nil || info.Size() != size {
			return "", false
		}
	}
	server, err := fetch.FindServer(folder)
	if err != nil {
		return "", false
	}
	if withRuntime {
		// An install made before the libraries were provided, or on a PC that had them, is completed.
		for _, f := range vcRuntime.Files {
			if size, ok := m.Files[runtimeKey(folder, server, f.Name)]; !ok || size != f.Size {
				return "", false
			}
		}
	}
	return server, true
}
