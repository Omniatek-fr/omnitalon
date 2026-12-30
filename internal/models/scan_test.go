package models

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func lm() []byte { return buildGGUF(lmKVs("llama"), tinyTensors()[:2], 0) }

// tail is a part of a split model: tensors only.
func tail() []byte {
	return buildGGUF([]kv{{"general.architecture", "llama"}, {"split.no", uint32(1)}, {"split.count", uint32(2)}}, tinyTensors()[:1], 0)
}

func first() []byte {
	return buildGGUF(lmKVs("llama", kv{"split.no", uint32(0)}, kv{"split.count", uint32(2)}), tinyTensors()[:1], 0)
}

func TestFromFile(t *testing.T) {
	dir := t.TempDir()
	o, err := FromFile(write(t, dir, "My-Model-Q4_K_M.gguf", lm()))
	if err != nil {
		t.Fatal(err)
	}
	if o.ID != "user/My-Model-Q4_K_M" || o.Quant != "Q4_K_M" || o.Arch != "llama" || o.Name != "Tiny" || o.Repo != "" ||
		len(o.Files) != 1 || o.Files[0].Path != filepath.Join(dir, "My-Model-Q4_K_M.gguf") || o.Files[0].Size <= 0 {
		t.Errorf("%+v", o)
	}
	// Any part of a split model leads to the whole.
	write(t, dir, "Big-Q8_0-00001-of-00002.gguf", first())
	last := write(t, dir, "Big-Q8_0-00002-of-00002.gguf", tail())
	o, err = FromFile(last)
	if err != nil || len(o.Files) != 2 || o.ID != "user/Big-Q8_0" || o.Quant != "Q8_0" {
		t.Errorf("split: %+v %v", o, err)
	}
	// A part missing, a part cut, a file cut: refused.
	write(t, dir, "Gone-00001-of-00003.gguf", first())
	write(t, dir, "Gone-00002-of-00003.gguf", tail())
	if _, err := FromFile(filepath.Join(dir, "Gone-00001-of-00003.gguf")); err == nil {
		t.Error("a model with a part missing is accepted")
	}
	write(t, dir, "Cut-00001-of-00002.gguf", first())
	write(t, dir, "Cut-00002-of-00002.gguf", tail()[:len(tail())-10])
	if _, err := FromFile(filepath.Join(dir, "Cut-00001-of-00002.gguf")); err == nil {
		t.Error("a model with a part cut is accepted")
	}
	if _, err := FromFile(write(t, dir, "cut.gguf", lm()[:len(lm())-10])); err == nil {
		t.Error("a cut file is accepted")
	}
	if _, err := FromFile(filepath.Join(dir, "absent.gguf")); err == nil {
		t.Error("an absent file is accepted")
	}
}

func TestScan(t *testing.T) {
	root := t.TempDir()
	user := filepath.Join(root, "user")
	os.MkdirAll(filepath.Join(user, "sub", "deeper"), 0o755)
	write(t, user, "a-Q4_K_M.gguf", lm())
	write(t, filepath.Join(user, "sub"), "b-Q8_0-00001-of-00002.gguf", first())
	write(t, filepath.Join(user, "sub"), "b-Q8_0-00002-of-00002.gguf", tail())
	write(t, filepath.Join(user, "sub"), "mmproj-b.gguf", lm())                                       // an annex
	write(t, filepath.Join(user, "sub"), "c.gguf.part", lm())                                         // a download in progress
	write(t, filepath.Join(user, "sub"), "cut.gguf", lm()[:100])                                      // cut short
	write(t, filepath.Join(user, "sub", "deeper"), "too-deep.gguf", lm())                             // two levels down
	write(t, filepath.Join(user, "sub"), "clip.gguf", buildGGUF(lmKVs("clip"), tinyTensors()[:1], 0)) // not a language model
	got := Scan([]string{user, filepath.Join(root, "absent")})
	var names []string
	for _, f := range got {
		names = append(names, f.Offer.ID)
		if len(f.Paths) != len(f.Offer.Files) {
			t.Errorf("%s: %d paths for %d files", f.Offer.ID, len(f.Paths), len(f.Offer.Files))
		}
	}
	if fmt.Sprint(names) != "[user/a-Q4_K_M user/b-Q8_0]" {
		t.Errorf("found %v", names)
	}
	if len(got[1].Paths) != 2 {
		t.Errorf("a split model is one: %v", got[1].Paths)
	}
	// Scan only reads.
	if es, _ := os.ReadDir(filepath.Join(user, "sub")); len(es) != 7 {
		t.Errorf("the folder changed: %d entries", len(es))
	}
}

func TestScanKnowsTheListAndItsOwnLayout(t *testing.T) {
	root := t.TempDir()
	b := lm()
	o := Offer{ID: "fam/q4", Repo: "o/r", Files: []File{{Path: "sub/Fam-Q4.gguf", Size: int64(len(b)), SHA256: "x", Role: "weights"}}}
	// The file of the user has the name and the size of the offer.
	p := write(t, root, "Fam-Q4.gguf", b)
	if k, ok := known([]Offer{o}, []string{p}); !ok || k.ID != "fam/q4" {
		t.Errorf("known: %+v %v", k, ok)
	}
	if _, ok := known([]Offer{o}, []string{write(t, root, "Fam-Q4.gguf", append(b, 0))}); ok {
		t.Error("another size is the same offer")
	}
	// The layout of the program: <folder>/<repo>/<file>.
	os.MkdirAll(filepath.Join(root, "o", "r", "sub"), 0o755)
	write(t, filepath.Join(root, "o", "r", "sub"), "Fam-Q4.gguf", b)
	if paths, ok := presentAt(o, func(f File) string { return Dest(root, o, f) }); !ok || paths[0] != filepath.Join(root, "o", "r", "sub", "Fam-Q4.gguf") {
		t.Errorf("layout: %v %v", paths, ok)
	}
}

func TestScanFollowsLinks(t *testing.T) {
	root := t.TempDir()
	store := filepath.Join(root, "blobs")
	user := filepath.Join(root, "user")
	os.MkdirAll(store, 0o755)
	os.MkdirAll(user, 0o755)
	target := write(t, store, "blob", lm())
	if err := os.Symlink(target, filepath.Join(user, "linked-Q4_K_M.gguf")); err != nil {
		t.Skip("no symbolic links here")
	}
	got := Scan([]string{user})
	if len(got) != 1 || got[0].Offer.ID != "user/linked-Q4_K_M" {
		t.Errorf("a linked file is missed: %+v", got)
	}
}
