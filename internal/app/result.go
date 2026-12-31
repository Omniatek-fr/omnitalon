package app

import (
	"context"
	"errors"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/Omniatek-fr/omnitalon/internal/api"
	"github.com/Omniatek-fr/omnitalon/internal/engine"
	"github.com/Omniatek-fr/omnitalon/internal/fault"
	"github.com/Omniatek-fr/omnitalon/internal/instance"
	"github.com/Omniatek-fr/omnitalon/internal/launch"
	"github.com/Omniatek-fr/omnitalon/internal/models"
	"github.com/Omniatek-fr/omnitalon/internal/report"
	"github.com/Omniatek-fr/omnitalon/internal/share"
	"github.com/Omniatek-fr/omnitalon/internal/store"
)

// missing gives the code of the contract to a trial that does not exist or has no answer.
func missing(err error) error {
	if err != nil && fault.Of(err).Code == "trial.none" {
		return fault.New("trial.missing", nil)
	}
	return err
}

func (a *App) Answer(_ context.Context, id int64) (api.Answer, error) {
	answer, err := a.runner.Answer(id)
	if err = missing(err); err != nil {
		return answer, err
	}
	owned, err := a.owned() // a file deleted by hand is not to be deleted again
	answer.Losers = slices.DeleteFunc(answer.Losers, func(p api.Present) bool { return owned[p.ID] == nil })
	return answer, err
}

func (a *App) Details(_ context.Context, id int64) (api.Details, error) {
	d, err := a.runner.Details(id)
	return d, missing(err)
}

// target reads in the store what a trial chose.
func (a *App) target(id int64) (launch.Target, error) {
	if id == 0 {
		var err error
		if id, err = a.store.LastDone(); err != nil {
			return launch.Target{}, err
		}
	}
	w, err := a.store.Trial(id)
	if err != nil {
		return launch.Target{}, missing(err)
	}
	if w.Answer != nil {
		for _, c := range w.Candidates {
			for _, row := range c.Configs {
				if row.ID != w.AnswerID || row.Loaded == nil {
					continue
				}
				config := row.Body
				config.Files = c.Paths
				return launch.Target{Model: c.ModelID, Name: c.Offer.Name, Config: config, Measured: row.Loaded.Command,
					Thinking: c.Offer.Thinking, Where: w.Answer.Winner.Where}, nil
			}
		}
	}
	return launch.Target{}, fault.New("trial.missing", nil)
}

// Launch starts the model of an answer with the options that were measured. The engine is the one of this program: a build that
// an update removed is replaced.
func (a *App) Launch(ctx context.Context, id int64) (api.Launched, error) {
	if a.testing() {
		return a.launcher.State(), fault.New("trial.running", nil)
	}
	a.starting.Store(true)
	defer a.starting.Store(false)
	begin := time.Now()
	l, err := a.launch(ctx, id)
	if err != nil {
		log.Printf("launch of the model of trial %d: failed after %.1f s: %s", id, time.Since(begin).Seconds(), fault.Of(err).Line())
	} else {
		log.Printf("launch of the model of trial %d: %s answers after %.1f s", id, l.Model, time.Since(begin).Seconds())
	}
	return l, a.failed(err)
}

func (a *App) launch(ctx context.Context, id int64) (api.Launched, error) {
	t, err := a.target(id)
	if err != nil {
		return api.Launched{}, err
	}
	log.Printf("launch of the model of trial %d: %s, measured with %q", id, t.Config.Line(), t.Measured)
	for _, f := range t.Config.Files {
		if _, err := os.Stat(f); err != nil {
			return api.Launched{}, fault.New("model.missing", withoutPath(err), "model", t.Name)
		}
	}
	in, err := a.install(ctx, t.Config.Variant, nil)
	if err != nil {
		return api.Launched{}, err
	}
	t.Server = in.Server
	return a.launcher.Start(ctx, t)
}

func (a *App) StopLaunch(context.Context) (api.Launched, error) {
	err := a.launcher.Stop()
	if err == nil {
		log.Print("the launched model is stopped")
	}
	return a.launcher.State(), a.failed(err)
}

func (a *App) Launched(context.Context) (api.Launched, error) {
	l := a.launcher.State()
	if l.Starting = a.starting.Load(); l.Starting {
		l.Fault = nil
	}
	if l.Fault != nil {
		log.Printf("the launched model does not answer any more: %s", l.Fault.Line())
		a.remember(l.Fault)
	}
	return l, nil
}

func (a *App) Command(_ context.Context, id int64, shell string) (string, error) {
	t, err := a.target(id)
	if err != nil {
		return "", err
	}
	text, err := a.launcher.Command(shell, t, runtime.GOOS)
	return text, a.failed(err)
}

func (a *App) Shortcut(_ context.Context, id int64) (string, error) {
	t, err := a.target(id)
	if err != nil {
		return "", err
	}
	w := id
	if w == 0 {
		if w, err = a.store.LastDone(); err != nil {
			return "", err
		}
	}
	args := launch.LaunchArgs(w)
	if usual, err := instance.DataDir(); err != nil || filepath.Clean(usual) != filepath.Clean(a.dir) {
		args = append(args, "--data", a.dir)
	}
	program := launch.ShortcutProgram(os.Args[0])
	path, err := launch.CreateShortcut(launch.Shortcut{Name: t.Name, Program: program, Args: args, Icon: icon(program)})
	if err != nil {
		return "", a.failed(fault.New("internal", withoutPath(err)))
	}
	var list []string
	if _, err := a.store.Setting(keyShortcuts, &list); err != nil {
		return path, a.failed(err)
	}
	if !slices.Contains(list, path) {
		list = append(list, path)
	}
	return path, a.failed(a.store.SetSetting(keyShortcuts, list)) // the uninstaller removes it
}

// icon finds the image that came with the program.
func icon(program string) string {
	names := []string{"omnitalon-256.png", "omnitalon.svg"}
	if runtime.GOOS == "windows" {
		names = []string{"omnitalon.ico"}
	}
	for _, name := range names {
		path := filepath.Join(filepath.Dir(program), name)
		if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
			return path
		}
	}
	if runtime.GOOS == "linux" {
		return "omnitalon" // the one that install.sh puts in the theme
	}
	return ""
}

func (a *App) Export(_ context.Context, id int64, to string) (api.Export, error) {
	t, err := a.target(id)
	if err != nil {
		return api.Export{}, err
	}
	var e api.Export
	if to == "ollama" {
		e, err = launch.Ollama(t)
	} else {
		shell := launch.Bash
		if runtime.GOOS == "windows" {
			shell = launch.PowerShell
		}
		e, err = launch.LMStudio(t, shell)
	}
	return e, a.failed(err)
}

// table is the list of the downloaded files, for the clean-up.
type table struct{ *store.Store }

func (t table) Files() ([]launch.Owned, error) {
	files, err := t.Store.Files()
	var out []launch.Owned
	for _, f := range files {
		out = append(out, launch.Owned{Path: f.Path, ModelID: f.ModelID, Size: f.Size})
	}
	return out, err
}

func (t table) Forget(path string) error { return t.RemoveFile(path) }

// Cleanup keeps the model that runs and those of the open trial.
func (a *App) Cleanup(_ context.Context, ids []string, confirm bool) ([]api.Present, error) {
	used := map[string]bool{}
	if l := a.launcher.State(); l.Running {
		used[l.Model] = true
	}
	open, err := a.store.OpenTrial()
	if err != nil {
		return nil, a.failed(err)
	}
	if open != 0 {
		w, err := a.store.Trial(open)
		if err != nil {
			return nil, a.failed(err)
		}
		for _, c := range w.Candidates {
			used[c.ModelID] = true
		}
	}
	cleaner := launch.Cleaner{Table: table{a.store}, Folder: a.settings().Folder, Name: a.name, InUse: func(id string) bool { return used[id] }}
	if !confirm {
		list, err := cleaner.List(ids)
		return list, a.failed(err)
	}
	gone, err := cleaner.Delete(ids)
	return gone, a.failed(err)
}

// Share writes what the user may send. Nothing leaves the PC here.
func (a *App) Share(ctx context.Context, id int64, kind, lang string) (text, url string, err error) {
	mask := a.source().Mask
	if kind == "card" {
		answer, err := a.Answer(ctx, id)
		if err != nil {
			return "", "", err
		}
		t := share.Card(lang, answer, a.version, mask)
		return t.Text, t.URL, nil
	}
	a.mu.Lock()
	last := a.last
	a.mu.Unlock()
	f := share.Failure{Program: a.version, Machine: a.machine(ctx, pcAge), Engine: EngineName, Bank: a.bank.Version}
	if last != nil {
		f.Fault = *last
	}
	run := a.runner.Run()
	f.Need, f.Model, f.Variant = run.Need, run.Model, run.Variant
	f.Log = lastLines(newest(a.logFile("engine"), a.logFile("launch")), 25)
	t := share.Problem(lang, f, mask)
	return t.Text, t.URL, nil
}

// newest is the file that was written last.
func newest(a, b string) string {
	x, errX := os.Stat(a)
	y, errY := os.Stat(b)
	if errX != nil || errY == nil && y.ModTime().After(x.ModTime()) {
		return b
	}
	return a
}

func lastLines(path string, n int) []string {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	if len(b) > 64<<10 {
		b = b[len(b)-64<<10:]
	}
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	return lines[max(0, len(lines)-n):]
}

// UninstallPlan lists what the program created in its folder and elsewhere. The caller holds the lock.
func UninstallPlan(dir string) (launch.Plan, error) {
	p := launch.Plan{Data: dir, Folder: defaultFolder(dir), Remove: append(launch.SQLiteFiles(DatabasePath(dir)), engine.Root(dir))}
	for _, name := range report.Logs {
		p.Remove = append(p.Remove, filepath.Join(dir, name))
	}
	if _, err := os.Stat(DatabasePath(dir)); err != nil {
		return p, nil // never started
	}
	err := listed(&p)
	if store.Unusable(err) { // the models that it lists stay, and are named; the rest goes
		log.Printf("uninstall: %v", err)
		p.Unlisted, err = true, nil
	}
	return p, err
}

// listed adds to the plan what the database holds.
func listed(p *launch.Plan) error {
	s, err := store.Open(DatabasePath(p.Data))
	if err != nil {
		return err
	}
	p.Close = s.Close
	a := &App{dir: p.Data, store: s}
	p.Folder = a.settings().Folder
	var begun []string
	_, err1 := s.Setting(keyShortcuts, &p.Shortcuts)
	_, err2 := s.Setting(keyDownloads, &begun)
	for _, path := range begun { // what a download that did not end left; a whole file there may be of another program
		p.Parts = append(p.Parts, path+models.PartSuffix)
	}
	p.Models, err = table{s}.Files()
	return errors.Join(err, err1, err2)
}
