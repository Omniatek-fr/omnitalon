package launch

import (
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Omniatek-fr/omnitalon/internal/api"
)

// Owned is one row of the file table: a file the program downloaded.
type Owned struct {
	Path    string
	ModelID string
	Size    int64
}

// Table is the file table of the store: the only source of what the program may delete.
type Table interface {
	Files() ([]Owned, error)
	Forget(path string) error
}

// Cleaner lists, then deletes, downloaded models.
type Cleaner struct {
	Table  Table
	Folder string                 // the models folder: it is never removed, and nothing outside it is pruned
	Name   func(id string) string // display name; the ID when nil
	InUse  func(id string) bool   // the model that runs is kept
}

// intact says that the row still describes a regular file that the program wrote: not a link, not another size.
func intact(o Owned) bool {
	st, err := os.Lstat(o.Path)
	return err == nil && st.Mode().IsRegular() && st.Size() == o.Size
}

// List says what Delete would remove for these models. It touches nothing.
func (c Cleaner) List(ids []string) ([]api.Present, error) {
	out, _, err := c.plan(ids)
	return out, err
}

func (c Cleaner) plan(ids []string) ([]api.Present, []Owned, error) {
	rows, err := c.Table.Files()
	if err != nil {
		return nil, nil, err
	}
	var present []api.Present
	var files []Owned
	for _, id := range ids {
		if c.InUse != nil && c.InUse(id) {
			continue
		}
		var size int64
		var mine []Owned
		for _, o := range rows {
			if o.ModelID == id && intact(o) {
				mine = append(mine, o)
				size += o.Size
			}
		}
		if len(mine) == 0 {
			continue
		}
		name := id
		if c.Name != nil {
			name = c.Name(id)
		}
		present = append(present, api.Present{ID: id, Name: name, SizeMiB: int(size >> 20), Ours: true})
		files = append(files, mine...)
	}
	return present, files, nil
}

// Delete removes the files of the table that belong to these models and still are what the table says, forgets them,
// and removes the folders they leave empty under the models folder. It returns what it removed.
func (c Cleaner) Delete(ids []string) ([]api.Present, error) {
	present, files, err := c.plan(ids)
	if err != nil {
		return nil, err
	}
	gone := map[string]bool{}
	for _, o := range files {
		if err := os.Remove(o.Path); err != nil && !os.IsNotExist(err) {
			return c.trim(present, gone), err
		}
		if err := c.Table.Forget(o.Path); err != nil {
			return c.trim(present, gone), err
		}
		gone[o.ModelID] = true
		c.prune(filepath.Dir(o.Path))
	}
	return c.trim(present, gone), nil
}

func (c Cleaner) trim(present []api.Present, gone map[string]bool) []api.Present {
	return slices.DeleteFunc(slices.Clone(present), func(p api.Present) bool { return !gone[p.ID] })
}

// prune removes dir, then its parents, while they are empty and inside the models folder.
func (c Cleaner) prune(dir string) {
	root := filepath.Clean(c.Folder)
	for c.Folder != "" && inside(root, dir) && filepath.Clean(dir) != root {
		if os.Remove(dir) != nil { // not empty, or not ours to remove
			return
		}
		dir = filepath.Dir(dir)
	}
}

// inside says that path is root or below it, by name.
func inside(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}
