package launch

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

type table struct{ rows []Owned }

func (t *table) Files() ([]Owned, error) { return slices.Clone(t.rows), nil }
func (t *table) Forget(p string) error {
	t.rows = slices.DeleteFunc(t.rows, func(o Owned) bool { return o.Path == p })
	return nil
}

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func exists(p string) bool { _, err := os.Lstat(p); return err == nil }

func TestCleanupListsFirstAndDeletesOnlyWhatTheTableDescribes(t *testing.T) {
	root := t.TempDir()
	models := filepath.Join(root, "models")
	a := filepath.Join(models, "a", "a.gguf")
	b := filepath.Join(models, "b", "b.gguf")
	c := filepath.Join(models, "c", "c.gguf")
	user := filepath.Join(models, "a", "mine.gguf") // next to a downloaded file, not in the table
	write(t, a, "aaaa")
	write(t, b, "bbbbbb") // replaced by the user since the download: other size
	write(t, c, "cc")
	write(t, user, "mine")
	tb := &table{rows: []Owned{{a, "a", 4}, {b, "b", 3}, {c, "c", 2}, {filepath.Join(root, "gone.gguf"), "d", 1}}}
	cl := Cleaner{Table: tb, Folder: models, InUse: func(id string) bool { return id == "c" }}

	list, err := cl.List([]string{"a", "b", "c", "d", "zzz"})
	if err != nil || len(list) != 1 || list[0].ID != "a" || !list[0].Ours {
		t.Fatalf("%+v %v", list, err)
	}
	if !exists(a) {
		t.Fatal("List deleted")
	}
	done, err := cl.Delete([]string{"a", "b", "c"})
	if err != nil || len(done) != 1 {
		t.Fatalf("%+v %v", done, err)
	}
	if exists(a) || !exists(b) || !exists(c) || !exists(user) || !exists(models) {
		t.Fatal("wrong files removed")
	}
	if len(tb.rows) != 3 {
		t.Fatalf("rows %v", tb.rows)
	}
	// The folder of a was kept: it holds a file of the user. Empty, it would have gone, not the models folder.
	os.Remove(user)
	write(t, a, "aaaa")
	tb.rows = append(tb.rows, Owned{a, "a", 4})
	if _, err := cl.Delete([]string{"a"}); err != nil || exists(filepath.Dir(a)) || !exists(models) {
		t.Fatalf("prune: %v", err)
	}
}

func TestCleanupNeverFollowsALink(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "outside.gguf")
	write(t, target, "data")
	link := filepath.Join(root, "models", "l.gguf")
	os.MkdirAll(filepath.Dir(link), 0o755)
	if err := os.Symlink(target, link); err != nil {
		t.Skip("no symlink")
	}
	cl := Cleaner{Table: &table{rows: []Owned{{link, "l", 4}}}, Folder: filepath.Dir(link)}
	if done, _ := cl.Delete([]string{"l"}); len(done) != 0 || !exists(link) || !exists(target) {
		t.Fatal("a link was followed or removed")
	}
}

func TestUninstallKeepsModelsOrDeletesOnlyThoseOfTheTable(t *testing.T) {
	root := t.TempDir()
	data := filepath.Join(root, "data")
	models := filepath.Join(root, "Mes modèles")
	db := filepath.Join(data, "omnitalon.db")
	eng := filepath.Join(data, "omnitalon-engine")
	foreignDir := filepath.Join(data, "notes")
	lnk := filepath.Join(root, "desktop", "Omnitalon.lnk")
	m := filepath.Join(models, "m.gguf")
	mine := filepath.Join(models, "mine.gguf")
	write(t, db, "db")
	write(t, filepath.Join(eng, ownerFile), ownerText)
	write(t, filepath.Join(eng, "e", "llama-server"), "x")
	write(t, filepath.Join(foreignDir, "todo.txt"), "user")
	write(t, lnk, "l")
	write(t, m, "mm")
	write(t, mine, "mine")
	plan := Plan{Data: data, Folder: models, Remove: []string{db, eng, foreignDir, filepath.Join(root, "outside.txt")},
		Shortcuts: []string{lnk}, Models: []Owned{{m, "m", 2}}}
	write(t, filepath.Join(root, "outside.txt"), "x")

	var out strings.Builder
	if code := Uninstall([]string{"--models", "keep"}, &out, func() (Plan, error) { return plan, nil }); code != 0 {
		t.Fatal(out.String())
	}
	if !exists(m) || exists(db) || exists(eng) || exists(lnk) || !exists(foreignDir) || !exists(filepath.Join(root, "outside.txt")) || !exists(data) {
		t.Fatalf("keep:\n%s", out.String())
	}
	if code := Uninstall([]string{"--models", "delete"}, &out, func() (Plan, error) { return plan, nil }); code != 0 {
		t.Fatal(out.String())
	}
	if exists(m) || !exists(mine) || !exists(models) {
		t.Fatalf("delete:\n%s", out.String())
	}
	for _, bad := range [][]string{nil, {"--models", "all"}, {"--models", "keep", "x"}} {
		if Uninstall(bad, &out, nil) != 2 {
			t.Fatalf("%v accepted", bad)
		}
	}
}

func TestUninstallClosesTheStoreBeforeRemoving(t *testing.T) {
	data := t.TempDir()
	db := filepath.Join(data, "omnitalon.db")
	write(t, db, "db")
	write(t, db+"-wal", "w")
	write(t, db+"-shm", "s")
	closed := false
	plan := Plan{Data: data, Remove: SQLiteFiles(db), Close: func() error { closed = true; return nil }}
	var out strings.Builder
	Uninstall([]string{"--models", "keep"}, &out, func() (Plan, error) { return plan, nil })
	if !closed || exists(db) || exists(db+"-wal") || exists(db+"-shm") || exists(data) {
		t.Fatalf("closed=%v:\n%s", closed, out.String())
	}
}
