package models

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// Found is a model already on this PC.
type Found struct {
	Offer Offer
	Paths []string // where its files are, in the order of Offer.Files for a model of the list
	Known bool     // Offer is an offer of the list: same file names and sizes
	Ours  bool     // under the folder of the program, at <folder>/<repo>/<file>
}

// Dest is where a file of an offer lives under the models folder.
func Dest(dir string, o Offer, f File) string {
	return filepath.Join(dir, filepath.FromSlash(o.Repo), filepath.FromSlash(f.Path))
}

// Scan finds the GGUF files already present, reading only. In each folder it looks for the files the program
// downloads (<folder>/<repo>/<file>), then for others in the folder itself and in its subfolders, one level down.
// A model in several parts is one model. A file that is not a language model, is cut short or has parts missing
// is left out. A file that has the name and the size of one of the list is that offer.
func Scan(dirs []string) []Found {
	list, _ := Load()
	var out []Found
	seen := map[string]bool{}
	add := func(f Found) {
		if !seen[f.Paths[0]] {
			seen[f.Paths[0]] = true
			out = append(out, f)
		}
	}
	for _, dir := range dirs {
		for _, o := range list {
			if paths, ok := presentAt(o, func(f File) string { return Dest(dir, o, f) }); ok {
				add(Found{Offer: o, Paths: paths, Known: true, Ours: true})
			}
		}
		for _, p := range candidates(dir) {
			if f, err := find(list, p); err == nil {
				add(f)
			}
		}
	}
	slices.SortStableFunc(out, func(a, b Found) int { return strings.Compare(a.Offer.ID, b.Offer.ID) })
	return out
}

// Find describes a file of the user: an offer of the list when it has its names and sizes, or a model of its own. The errors
// are those of FromFile.
func Find(path string) (Found, error) {
	list, _ := Load()
	return find(list, path)
}

func find(list []Offer, path string) (Found, error) {
	o, err := FromFile(path)
	if err != nil {
		return Found{}, err
	}
	f := Found{Offer: o, Paths: make([]string, len(o.Files))}
	for i, part := range o.Files {
		f.Paths[i] = part.Path
	}
	if k, ok := known(list, f.Paths); ok {
		f.Offer, f.Known = k, true
	}
	return f, nil
}

// presentAt says whether every file of the offer is where where() puts it, with its size.
func presentAt(o Offer, where func(File) string) ([]string, bool) {
	paths := make([]string, len(o.Files))
	for i, f := range o.Files {
		fi, err := os.Stat(where(f))
		if err != nil || !fi.Mode().IsRegular() || fi.Size() != f.Size {
			return nil, false
		}
		paths[i] = where(f)
	}
	return paths, true
}

// known finds the offer whose files have the names and sizes of these paths.
func known(list []Offer, paths []string) (Offer, bool) {
	size := map[string]int64{}
	for _, p := range paths {
		if fi, err := os.Stat(p); err == nil {
			size[filepath.Base(p)] = fi.Size()
		}
	}
	for _, o := range list {
		ok := true
		for _, f := range o.Files {
			if n, found := size[filepath.Base(f.Path)]; !found || n != f.Size {
				ok = false
			}
		}
		if ok {
			return o, true
		}
	}
	return Offer{}, false
}

// candidates lists the first (or only) file of each model in dir and in its subfolders.
func candidates(dir string) []string {
	var out []string
	var walk func(d string, depth int)
	walk = func(d string, depth int) {
		es, err := os.ReadDir(d)
		if err != nil {
			return
		}
		for _, e := range es {
			p := filepath.Join(d, e.Name())
			switch {
			case e.IsDir() && depth == 0:
				walk(p, 1)
			case isFile(p, e) && !annex(e.Name()):
				if m := partName.FindStringSubmatch(e.Name()); m == nil || m[2] == "00001" {
					out = append(out, p)
				}
			}
		}
	}
	walk(dir, 0)
	return out
}

var quantName = regexp.MustCompile(`(?i)(UD-)?(I?Q[0-9](_[0-9A-Z]+)*|BF16|F16|F32|MXFP4|NVFP4)`)

// FromFile describes a GGUF file of the user. It reads the header only, and refuses a file that is cut short
// (ErrTruncated), has a part missing, is not a GGUF (ErrNotGGUF) or is not a language model (ErrNotLM).
func FromFile(path string) (Offer, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return Offer{}, err
	}
	base := filepath.Base(abs)
	m := partName.FindStringSubmatch(base)
	if m != nil && m[2] != "00001" { // any part leads to the first one
		abs = filepath.Join(filepath.Dir(abs), fmt.Sprintf("%s-00001-of-%s.gguf", m[1], m[3]))
		base = filepath.Base(abs)
	}
	files, err := parts(abs)
	if err != nil {
		return Offer{}, fmt.Errorf("%w: %w", ErrTruncated, err)
	}
	meta, err := ReadGGUF(files[0])
	if err != nil {
		return Offer{}, err
	}
	o := Offer{
		Name: meta.Name, Arch: meta.Arch, Experts: meta.Experts > 0, CtxTrain: meta.CtxTrain,
		License: License{ID: "user", Free: true}, Thinking: "none",
	}
	if meta.SplitOf > 1 && meta.SplitOf != len(files) {
		return Offer{}, ErrTruncated
	}
	for i, p := range files {
		fi, err := os.Stat(p)
		if err != nil {
			return Offer{}, err
		}
		if i > 0 { // the other parts hold tensors only: their header must not promise more than they hold
			f, err := os.Open(p)
			if err != nil {
				return Offer{}, err
			}
			_, err = parseHeader(f, fi.Size())
			f.Close()
			if err != nil {
				return Offer{}, err
			}
		}
		o.Files = append(o.Files, File{Path: p, Size: fi.Size(), Role: "weights"})
	}
	stem := strings.TrimSuffix(base, ".gguf")
	if m != nil {
		stem = m[1]
	}
	o.ID = "user/" + stem
	if o.Name == "" {
		o.Name = stem
	}
	o.Quant = strings.ToUpper(quantName.FindString(stem))
	return o, nil
}

// isFile says whether an entry is a regular file, or a link to one (the layout of download caches).
func isFile(p string, e os.DirEntry) bool {
	if e.Type().IsRegular() {
		return true
	}
	if e.Type()&os.ModeSymlink == 0 {
		return false
	}
	fi, err := os.Stat(p)
	return err == nil && fi.Mode().IsRegular()
}
