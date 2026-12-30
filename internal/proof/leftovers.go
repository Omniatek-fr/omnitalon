package proof

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"
)

// maxEntries bounds the walk of one folder. A folder that holds more is not proved clean: the check fails and says so.
const maxEntries = 500_000

type entry struct {
	Size int64
	Dir  bool
}

// rootSpec is a folder to compare. A required folder that cannot be read makes the check fail: nothing was compared there.
type rootSpec struct {
	Name, Path string
	Required   bool
	Err        error
	Flat       bool // only the files and folders at its root: the subfolders belong to the user
}

type rootInfo struct {
	Name, Path string // Path is the folder after links and short names are resolved
	Entries    int
	Err        string
	Required   bool
}

type snapshot struct {
	entries map[string]entry
	roots   []rootInfo
	unread  []string // subfolders that could not be read, with the reason
	cut     []string // folders that hold more than maxEntries
}

// what the start of the run knows: the files of the user and the children that the program already had.
type baseline struct {
	files    *snapshot
	children map[string]bool
	err      error
}

// canon gives one form to a path: absolute, links followed, long names. A path that does not exist yet keeps its last
// elements as they are.
func canon(p string) string {
	if p == "" {
		return ""
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		abs = p
	}
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		return resolved
	}
	dir, base := filepath.Split(abs)
	dir = filepath.Clean(dir)
	if dir == abs || dir == "." {
		return abs
	}
	return filepath.Join(canon(dir), base)
}

// within says whether path is root or below it.
func within(path, root string) bool {
	if root == "" {
		return false
	}
	path, root = filepath.Clean(path), filepath.Clean(root)
	if runtime.GOOS == "windows" {
		path, root = strings.ToLower(path), strings.ToLower(root)
	}
	rel, err := filepath.Rel(root, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func watched() []rootSpec {
	roots := []rootSpec{{Name: "temporaire", Path: os.TempDir(), Required: true}}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return append(roots, rootSpec{Name: "dossier personnel", Required: true, Err: fmt.Errorf("introuvable : %v", err)})
	}
	roots = append(roots, rootSpec{Name: "dossier personnel (racine)", Path: home, Required: true, Flat: true})
	return append(roots, userFolders(home)...)
}

// takeSnapshot lists every file of the watched folders, except the working folder and the report. Each folder is resolved
// first, so that a link or a short name does not hide what is below it.
func takeSnapshot(o Options) *snapshot {
	s := &snapshot{entries: map[string]entry{}}
	work, out := canon(o.WorkDir), canon(o.Out)
	skip := func(p string) bool {
		return within(p, work) || out != "" && (within(p, out) || within(p, MarkdownPath(out)))
	}
	seen := map[string]bool{}
	for _, spec := range watched() {
		info := rootInfo{Name: spec.Name, Required: spec.Required}
		if spec.Err != nil {
			info.Err = spec.Err.Error()
			s.roots = append(s.roots, info)
			continue
		}
		root := canon(spec.Path)
		info.Path = root
		key := root
		if runtime.GOOS == "windows" {
			key = strings.ToLower(key)
		}
		if seen[key+fmt.Sprint(spec.Flat)] {
			continue
		}
		seen[key+fmt.Sprint(spec.Flat)] = true
		if spec.Flat {
			s.flat(root, &info, skip)
		} else {
			s.walk(root, &info, skip)
		}
		s.roots = append(s.roots, info)
	}
	return s
}

func (s *snapshot) walk(root string, info *rootInfo, skip func(string) bool) {
	if fi, err := os.Stat(root); err != nil {
		info.Err = err.Error()
		return
	} else if !fi.IsDir() {
		info.Err = "n'est pas un dossier"
		return
	}
	// The root is listed with ReadDir, which follows a junction; WalkDir would stop at it. Each entry is then walked.
	list, err := os.ReadDir(root)
	if err != nil {
		info.Err = err.Error()
		return
	}
	count := 0
	visit := func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			s.unread = append(s.unread, fmt.Sprintf("%s : %v", p, err))
			if d != nil && d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if skip(p) {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil // SkipDir on a file would skip its neighbours
		}
		if count++; count > maxEntries {
			s.cut = append(s.cut, root)
			return fs.SkipAll
		}
		if fi, err := d.Info(); err == nil {
			s.entries[p] = entry{fi.Size(), d.IsDir()}
			info.Entries++
		}
		return nil
	}
	for _, d := range list {
		p := filepath.Join(root, d.Name())
		if d.IsDir() {
			filepath.WalkDir(p, visit)
		} else {
			visit(p, d, nil)
		}
		if count > maxEntries {
			return
		}
	}
}

func (s *snapshot) flat(root string, info *rootInfo, skip func(string) bool) {
	list, err := os.ReadDir(root)
	if err != nil {
		info.Err = err.Error()
		return
	}
	for _, d := range list {
		p := filepath.Join(root, d.Name())
		if _, done := s.entries[p]; done || skip(p) {
			continue
		}
		if fi, err := d.Info(); err == nil {
			s.entries[p] = entry{fi.Size(), d.IsDir()}
			info.Entries++
		}
	}
}

// problems lists the folders that could not be compared although they had to be.
func (s *snapshot) problems() []string {
	var out []string
	for _, r := range s.roots {
		if r.Err != "" && r.Required {
			out = append(out, fmt.Sprintf("dossier %s non comparé : %s", r.Name, r.Err))
		}
	}
	return out
}

func (s *snapshot) summary() string {
	var lines []string
	for _, r := range s.roots {
		switch {
		case r.Err != "":
			lines = append(lines, fmt.Sprintf("%s : %s (non comparé : %s)", r.Name, r.Path, r.Err))
		default:
			lines = append(lines, fmt.Sprintf("%s : %s (%d éléments)", r.Name, r.Path, r.Entries))
		}
	}
	return strings.Join(lines, "\n  ")
}

func describe(p string, e entry) string {
	if e.Dir {
		return p + " (dossier)"
	}
	return fmt.Sprintf("%s (%d octets)", p, e.Size)
}

func listed(lines []string) string {
	const shown = 100
	text := strings.Join(lines[:min(len(lines), shown)], "\n  ")
	if len(lines) > shown {
		text += fmt.Sprintf("\n  … et %d autres", len(lines)-shown)
	}
	return text
}

// takeBaseline records the user's files and the children that exist before anything starts: a system may give the
// program helpers of its own, a console host for instance.
func takeBaseline(o Options) baseline {
	b := baseline{files: takeSnapshot(o), children: map[string]bool{}}
	list, err := childProcesses()
	if err != nil {
		b.err = err
	}
	for _, c := range list {
		b.children[c.key()] = true
	}
	return b
}

// checkLeftovers compares the folders of the user as they were at the start and as they are now. Every new file is listed,
// whoever wrote it: another program may have, and the reader decides, so it fails the check with Strict only. A child that
// was not there at the start, by number and start time, is always a failure.
func checkLeftovers(ctx context.Context, o Options, before baseline) Check {
	if before.err != nil {
		return failure("liste des processus enfants du début impossible : %v", before.err)
	}
	if p := before.files.problems(); len(p) > 0 {
		return failure("inventaire du début impossible, rien n'a été comparé :\n  %s", strings.Join(p, "\n  "))
	}
	var children []string
	for i := 0; i < 50; i++ { // the end of a child may take a moment to show
		list, err := childProcesses()
		if err != nil {
			return failure("liste des processus enfants impossible : %v", err)
		}
		children = children[:0]
		for _, c := range list {
			if !before.children[c.key()] {
				children = append(children, c.String())
			}
		}
		if len(children) == 0 {
			break
		}
		select {
		case <-ctx.Done():
		case <-time.After(100 * time.Millisecond):
		}
	}
	after := takeSnapshot(o)
	if p := after.problems(); len(p) > 0 {
		return failure("inventaire de la fin impossible, rien n'a été comparé :\n  %s", strings.Join(p, "\n  "))
	}

	var added, changed []string
	for p, e := range after.entries {
		old, ok := before.files.entries[p]
		switch {
		case !ok:
			added = append(added, describe(p, e))
		case old.Size != e.Size && !e.Dir:
			changed = append(changed, fmt.Sprintf("%s : %d → %d octets", p, old.Size, e.Size))
		}
	}
	slices.Sort(added)
	slices.Sort(changed)

	var bad, news []string
	if len(children) > 0 {
		bad = append(bad, fmt.Sprintf("%d processus enfants neufs encore actifs :\n  %s", len(children), listed(children)))
	}
	if len(added) > 0 {
		news = append(news, fmt.Sprintf("%d éléments neufs (écrits par ce programme ou par un autre) :\n  %s", len(added), listed(added)))
	}
	if len(after.cut) > 0 {
		news = append(news, "inventaire tronqué, dossier trop grand pour être prouvé propre : "+strings.Join(after.cut, ", "))
	}
	if o.Strict {
		bad, news = append(bad, news...), nil
	}
	note := fmt.Sprintf("dossiers comparés (avant %d éléments, après %d) :\n  %s", len(before.files.entries), len(after.entries), after.summary())
	if len(changed) > 0 {
		note += fmt.Sprintf("\ntaille modifiée (information) :\n  %s", listed(changed))
	}
	if n := len(after.unread); n > 0 {
		note += fmt.Sprintf("\n%d sous-dossiers illisibles, non comparés :\n  %s", n, listed(after.unread))
	}
	if len(news) > 0 {
		note = "information : " + strings.Join(news, "\n") + "\n" + note
	} else {
		note = "aucun fichier neuf ; " + note
	}
	if len(bad) > 0 {
		return failure("%s\n%s", strings.Join(bad, "\n"), note)
	}
	return Check{OK: true, Detail: "aucun processus enfant neuf ; " + note}
}
