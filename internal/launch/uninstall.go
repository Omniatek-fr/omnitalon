package launch

import (
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// Uninstall choices for the downloaded models.
const (
	KeepModels   = "keep"
	DeleteModels = "delete"
)

// ownerFile marks a folder that the program created and may remove whole: the same file and text as the engine package writes.
const (
	ownerFile = ".omnitalon-owner"
	ownerText = "Folder created by Omnitalon. Everything in it can be removed by Omnitalon.\n"
)

// Plan is what the program created, as its store and its folders say.
type Plan struct {
	Data      string   // the folder of the program's data
	Folder    string   // the models folder: emptied folders under it go, it stays
	Remove    []string // files and folders of the program inside Data; a folder goes only with its owner file
	Shortcuts []string // the shortcuts the program wrote, as returned by CreateShortcut
	Models    []Owned  // the file table
	Unlisted  bool     // the file table cannot be read: the models stay, and their folder is named
	Parts     []string // the unfinished downloads: useless to anyone, they always go
	// Close releases what holds files of Data open (the store). Apply calls it once, before it removes anything:
	// Windows cannot delete an open database. Nil: nothing to close.
	Close func() error
}

// Result lists what happened: removed and kept paths.
type Result struct {
	Removed, Kept []string
	Err           error // of Plan.Close: the database may then be among the kept files
}

// Apply deletes what the program created. Models go only on DeleteModels, and then only the files of the table that
// are still what the table says. Nothing else is touched: a file of the user in a folder of the program keeps it.
func (p Plan) Apply(models string) Result {
	var r Result
	if p.Close != nil {
		r.Err = p.Close()
	}
	rm := func(path string) {
		if err := os.Remove(path); err == nil {
			r.Removed = append(r.Removed, path)
		} else if !os.IsNotExist(err) {
			r.Kept = append(r.Kept, path)
		}
	}
	rmAll := func(path string) {
		if os.RemoveAll(path) == nil {
			r.Removed = append(r.Removed, path)
		} else {
			r.Kept = append(r.Kept, path)
		}
	}
	for _, s := range p.Shortcuts {
		if ownedBundle(s) { // macOS: a folder
			rmAll(s)
		} else {
			rm(s)
		}
	}
	if models == DeleteModels {
		for _, o := range p.Models {
			if !intact(o) {
				r.Kept = append(r.Kept, o.Path)
				continue
			}
			rm(o.Path)
			Cleaner{Folder: p.Folder}.prune(filepath.Dir(o.Path))
		}
	} else {
		for _, o := range p.Models {
			r.Kept = append(r.Kept, o.Path)
		}
	}
	if p.Unlisted {
		if in, err := os.ReadDir(p.Folder); err == nil && len(in) > 0 {
			r.Kept = append(r.Kept, p.Folder)
		}
	}
	for _, path := range p.Parts {
		if info, err := os.Lstat(path); err == nil && info.Mode().IsRegular() {
			rm(path)
			Cleaner{Folder: p.Folder}.prune(filepath.Dir(path))
		}
	}
	for _, path := range p.Remove {
		if !inside(p.Data, path) || filepath.Clean(path) == filepath.Clean(p.Data) {
			r.Kept = append(r.Kept, path)
			continue
		}
		st, err := os.Lstat(path)
		switch {
		case os.IsNotExist(err):
		case err != nil:
			r.Kept = append(r.Kept, path)
		case st.IsDir() && !owned(path):
			r.Kept = append(r.Kept, path)
		case st.IsDir():
			rmAll(path)
		default:
			rm(path)
		}
	}
	if os.Remove(p.Data) == nil {
		r.Removed = append(r.Removed, p.Data)
	}
	return r
}

func owned(dir string) bool {
	b, err := os.ReadFile(filepath.Join(dir, ownerFile))
	return err == nil && string(b) == ownerText
}

// Uninstall is the command "omnitalon uninstall --models keep|delete". load reads the plan from the store and the
// folders. It prints one line per path, "removed <path>" or "kept <path>", and returns the exit code: 0, 1 for a
// failure, 2 for a wrong command line.
func Uninstall(args []string, out io.Writer, load func() (Plan, error)) int {
	fs := flag.NewFlagSet("uninstall", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	models := fs.String("models", "", "keep|delete")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 || (*models != KeepModels && *models != DeleteModels) {
		fmt.Fprintln(out, "usage: omnitalon uninstall --models keep|delete")
		return 2
	}
	plan, err := load()
	if err != nil {
		fmt.Fprintln(out, "error", err)
		return 1
	}
	r := plan.Apply(*models)
	if plan.Unlisted {
		fmt.Fprintln(out, "the list of the models cannot be read: they stay, in", plan.Folder, "or in the folder you chose")
	}
	for _, p := range r.Removed {
		fmt.Fprintln(out, "removed", p)
	}
	for _, p := range r.Kept {
		fmt.Fprintln(out, "kept", p)
	}
	if r.Err != nil {
		fmt.Fprintln(out, "error", r.Err)
		return 1
	}
	return 0
}

// SQLiteFiles lists a database file and the files SQLite keeps beside it: put them all in Plan.Remove.
func SQLiteFiles(db string) []string { return []string{db, db + "-wal", db + "-shm", db + "-journal"} }
