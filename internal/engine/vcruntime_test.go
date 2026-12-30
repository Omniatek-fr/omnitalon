package engine

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Omniatek-fr/omnitalon/internal/fault"
)

func TestRuntimeNeeded(t *testing.T) {
	read := func(m map[string]fileVersion) func(string) (fileVersion, error) {
		return func(name string) (fileVersion, error) {
			v, ok := m[name]
			if !ok {
				return fileVersion{}, os.ErrNotExist
			}
			if v.Major < 0 {
				return fileVersion{}, errors.New("version unreadable")
			}
			return v, nil
		}
	}
	all := func(v fileVersion) map[string]fileVersion {
		return map[string]fileVersion{"msvcp140.dll": v, "vcruntime140.dll": v, "vcruntime140_1.dll": v}
	}
	mixed := all(fileVersion{14, 44})
	mixed["vcruntime140_1.dll"] = fileVersion{14, 29}
	missing := all(fileVersion{14, 44})
	delete(missing, "vcruntime140_1.dll")
	unreadable := all(fileVersion{14, 44})
	unreadable["msvcp140.dll"] = fileVersion{Major: -1}
	for name, c := range map[string]struct {
		files map[string]fileVersion
		want  bool
	}{
		"recent":             {all(fileVersion{14, 44}), false},
		"threshold":          {all(fileVersion{14, 40}), false},
		"newer major":        {all(fileVersion{15, 0}), false},
		"old":                {all(fileVersion{14, 39}), true},
		"very old":           {all(fileVersion{12, 0}), true},
		"one old":            {mixed, true},
		"one absent":         {missing, true},
		"all absent":         {nil, true},
		"version unreadable": {unreadable, true},
	} {
		if got := runtimeNeeded(read(c.files)); got != c.want {
			t.Errorf("%s : runtimeNeeded = %v, attendu %v", name, got, c.want)
		}
	}
}

const wheelDir = "msvc_runtime-1.0.data/data/Scripts/"

type fakeRuntime struct {
	wheel []byte
	set   runtimeSet
}

// fakeWheel builds a zip with the three files, a decoy next to them and a file with a path that climbs out of the folder.
func fakeWheel(t *testing.T) fakeRuntime {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	var files []runtimeFile
	add := func(name string, body []byte) {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		w.Write(body)
	}
	for _, n := range []string{"msvcp140.dll", "vcruntime140.dll", "vcruntime140_1.dll"} {
		body := []byte("fake " + n)
		add(wheelDir+n, body)
		files = append(files, runtimeFile{Name: n, Path: wheelDir + n, Size: int64(len(body)), SHA256: digest(body)})
	}
	add(wheelDir+"concrt140.dll", []byte("decoy"))
	add("../escape.dll", []byte("escape"))
	add("msvc_runtime-1.0.dist-info/METADATA", []byte("meta"))
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return fakeRuntime{wheel: buf.Bytes(), set: runtimeSet{
		Archive: Asset{Name: "msvc_runtime-1.0.whl", SHA256: digest(buf.Bytes()), Size: int64(buf.Len())},
		Files:   files,
	}}
}

// useRuntime replaces the pinned source, the Windows decision and the signature check for one test.
func useRuntime(t *testing.T, set runtimeSet, wanted bool, verify func(string) error) {
	t.Helper()
	oldSet, oldWanted, oldVerify := vcRuntime, runtimeWanted, verifySigned
	vcRuntime, runtimeWanted, verifySigned = set, func() bool { return wanted }, verify
	t.Cleanup(func() { vcRuntime, runtimeWanted, verifySigned = oldSet, oldWanted, oldVerify })
}

func listFiles(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			out = append(out, filepath.ToSlash(strings.TrimPrefix(p, dir)))
		}
		return nil
	})
	return out
}

func TestRuntimeFilesArePinned(t *testing.T) {
	fr := fakeWheel(t)
	wheel := filepath.Join(t.TempDir(), "a.whl")
	if err := os.WriteFile(wheel, fr.wheel, 0o644); err != nil {
		t.Fatal(err)
	}
	var checked []string
	ok := func(p string) error { checked = append(checked, filepath.Base(p)); return nil }

	dest := t.TempDir()
	if err := extractRuntime(wheel, dest, fr.set.Files, ok); err != nil {
		t.Fatal(err)
	}
	got := listFiles(t, dest)
	if len(got) != 3 || len(checked) != 3 {
		t.Fatalf("only the three expected files must be extracted and checked: %v, checked %v", got, checked)
	}
	for _, f := range fr.set.Files {
		if b, err := os.ReadFile(filepath.Join(dest, f.Name)); err != nil || string(b) != "fake "+f.Name {
			t.Errorf("%s : contenu %q, erreur %v", f.Name, b, err)
		}
	}
	if _, err := os.Stat(filepath.Join(dest, "..", "escape.dll")); err == nil {
		t.Error("a path that leaves the folder was extracted")
	}

	// One wrong digest stops everything and leaves no file.
	bad := append([]runtimeFile(nil), fr.set.Files...)
	bad[2].SHA256 = strings.Repeat("0", 64)
	dest = t.TempDir()
	if err := extractRuntime(wheel, dest, bad, ok); err == nil || !strings.Contains(err.Error(), bad[2].Name) {
		t.Fatalf("une empreinte fausse doit nommer le fichier : %v", err)
	}
	if left := listFiles(t, dest); len(left) != 0 {
		t.Fatalf("files left after a wrong digest: %v", left)
	}
	// A wrong size is refused the same way.
	bad = append([]runtimeFile(nil), fr.set.Files...)
	bad[0].Size++
	dest = t.TempDir()
	if err := extractRuntime(wheel, dest, bad, ok); err == nil || len(listFiles(t, dest)) != 0 {
		t.Fatalf("a wrong size must stop everything: %v", err)
	}
	// A file absent from the archive is refused.
	missing := append([]runtimeFile(nil), fr.set.Files...)
	missing[1].Path = wheelDir + "absent.dll"
	if err := extractRuntime(wheel, t.TempDir(), missing, ok); err == nil {
		t.Fatal("a file missing from the archive must be refused")
	}
	// A signature refusal on the last file removes the files already written.
	dest = t.TempDir()
	refuse := func(p string) error {
		if filepath.Base(p) == "vcruntime140_1.dll" {
			return errors.New("signature refused")
		}
		return nil
	}
	if err := extractRuntime(wheel, dest, fr.set.Files, refuse); err == nil || !strings.Contains(err.Error(), "signature refused") {
		t.Fatalf("la signature refused doit arrêter : %v", err)
	}
	if left := listFiles(t, dest); len(left) != 0 {
		t.Fatalf("files left after a refused signature: %v", left)
	}
}

func TestRuntimeIsPartOfTheInstall(t *testing.T) {
	archive, model := fakeArchive(t), []byte("not a model")
	fr := fakeWheel(t)
	var hits atomic.Int32
	srv := serve(t, map[string][]byte{"/llama-test.tar.gz": archive, "/tiny.gguf": model, "/vc.whl": fr.wheel}, &hits)
	llama, tiny := assets(srv, archive, model)
	set := fr.set
	set.Archive.URL = srv.URL + "/vc.whl"
	ok := func(string) error { return nil }

	// Windows does not need the files: nothing is downloaded for them.
	useRuntime(t, set, false, ok)
	dir := t.TempDir()
	server, _, err := install(context.Background(), dir, llama, tiny)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(server), "msvcp140.dll")); err == nil {
		t.Fatal("the libraries must not be placed when Windows has them")
	}

	// The same install, completed at the next call on a Windows that needs them: only the 2 MB archive is downloaded.
	useRuntime(t, set, true, ok)
	before := hits.Load()
	server, _, err = install(context.Background(), dir, llama, tiny)
	if err != nil {
		t.Fatal(err)
	}
	if d := hits.Load() - before; d != 1 {
		t.Fatalf("only the archive of the libraries must be downloaded: %d requests", d)
	}
	var paths []string
	for _, f := range set.Files {
		p := filepath.Join(filepath.Dir(server), f.Name)
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("%s is missing beside llama-server: %v", f.Name, err)
		}
		paths = append(paths, p)
	}
	raw, err := os.ReadFile(filepath.Join(Root(dir), folderName(CPU), markerName))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range set.Files {
		if !strings.Contains(string(raw), `"llama-test/`+f.Name+`":`+strconv.FormatInt(f.Size, 10)) {
			t.Errorf("%s n'est pas dans le marqueur : %s", f.Name, raw)
		}
	}

	// A deleted file is repaired; a complete install downloads nothing.
	if err := os.Remove(paths[1]); err != nil {
		t.Fatal(err)
	}
	if _, _, err := install(context.Background(), dir, llama, tiny); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(paths[1]); err != nil {
		t.Fatalf("file not repaired: %v", err)
	}
	before = hits.Load()
	if _, _, err := install(context.Background(), dir, llama, tiny); err != nil {
		t.Fatal(err)
	}
	if hits.Load() != before {
		t.Fatalf("a complete install downloads nothing: %d more requests", hits.Load()-before)
	}
	if left := listFiles(t, filepath.Join(Root(dir), "downloads")); len(left) != 0 {
		t.Fatalf("archive left in downloads: %v", left)
	}

	// A refused signature installs nothing.
	dir2 := t.TempDir()
	useRuntime(t, set, true, func(string) error { return errors.New("signature refused") })
	before = hits.Load()
	if _, _, err := install(context.Background(), dir2, llama, tiny); err == nil || !strings.Contains(err.Error(), "signature refused") {
		t.Fatalf("erreur = %v", err)
	}
	if _, err := os.Stat(filepath.Join(Root(dir2), folderName(CPU))); err == nil {
		t.Fatal("nothing must be installed after a refusal")
	}
	if d := hits.Load() - before; d != 1 {
		t.Fatalf("the engine must not be downloaded after a refusal: %d requests", d)
	}
	if left, _ := filepath.Glob(filepath.Join(Root(dir2), folderName(CPU)+".runtime.partial")); len(left) != 0 {
		t.Fatalf("staging folder left: %v", left)
	}

	// A download that fails says what is missing and gives the link.
	dir3 := t.TempDir()
	gone := set
	gone.Archive.URL = srv.URL + "/absent.whl"
	useRuntime(t, gone, true, ok)
	_, _, err = install(context.Background(), dir3, llama, tiny)
	var f *fault.Fault
	if !errors.As(err, &f) || f.Code != "engine.vcruntime" || !strings.Contains(f.Params["files"].(string), "msvcp140.dll") ||
		f.Params["url"] != "https://aka.ms/vs/17/release/vc_redist.x64.exe" {
		t.Fatalf("erreur = %v", err)
	}
	if _, err := os.Stat(filepath.Join(Root(dir3), folderName(CPU))); err == nil {
		t.Fatal("nothing must be installed when the download fails")
	}
}
