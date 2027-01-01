// Package app joins the packages into the program behind the interface: it is the server.Core of the real program, and of
// "omnitalon --demo".
package app

import (
	"cmp"
	"context"
	"errors"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Omniatek-fr/omnitalon/internal/api"
	"github.com/Omniatek-fr/omnitalon/internal/bank"
	"github.com/Omniatek-fr/omnitalon/internal/engine"
	"github.com/Omniatek-fr/omnitalon/internal/fault"
	"github.com/Omniatek-fr/omnitalon/internal/hardware"
	"github.com/Omniatek-fr/omnitalon/internal/instance"
	"github.com/Omniatek-fr/omnitalon/internal/launch"
	"github.com/Omniatek-fr/omnitalon/internal/measure"
	"github.com/Omniatek-fr/omnitalon/internal/models"
	"github.com/Omniatek-fr/omnitalon/internal/pick"
	"github.com/Omniatek-fr/omnitalon/internal/sandbox"
	"github.com/Omniatek-fr/omnitalon/internal/server"
	"github.com/Omniatek-fr/omnitalon/internal/store"
	"github.com/Omniatek-fr/omnitalon/internal/trial"
)

// EngineName is the engine of every trial.
const EngineName = "llama.cpp " + engine.Build

// Keys of the settings in the store. The keys "proofs/..." belong to package trial.
const (
	keySettings  = "settings"  // api.Settings
	keyNeed      = "need"      // api.Need
	keyChanges   = "plan"      // changes
	keySpeed     = "net/bps"   // int64, of the last download
	keyDownloads = "downloads" // []string: files that the program began to download
	keyShortcuts = "shortcuts" // []string
)

const (
	pcAge     = time.Minute      // a plan older than this reads the PC again
	pcTimeout = 25 * time.Second // a driver that hangs must not hold the page
)

// App is the program. It implements server.Core.
type App struct {
	server.Feed
	dir, version string
	store        *store.Store
	box          *sandbox.Box
	bank         *bank.Bank
	bench        *measure.Llama
	runner       *trial.Runner
	launcher     *launch.Launcher
	offers       []models.Offer
	leave        func() // ends the subscription to the runner

	mu      sync.Mutex // the fields below
	pc      hardware.Machine
	found   []models.Found // files of the models folder
	readAt  time.Time
	reading chan struct{} // closed when the reading in progress ends
	servers map[string]string
	bps     int64     // of the network, 0 unknown
	probed  time.Time // last look at the network
	offline bool      // what it said
	last    *fault.Fault
	told    []string // what could not be read of the PC the last time, for the log

	reported string // text of the last diagnostic file

	starting atomic.Bool // a model is being launched
	picking  atomic.Bool // a window to choose a folder or a file is open
}

var _ server.Core = (*App)(nil)

// DatabasePath is the file that holds everything the program knows.
func DatabasePath(dir string) string { return filepath.Join(dir, "omnitalon.db") }

// Open starts the program on a data folder. The caller holds the lock of the instance.
func Open(dir, version string) (*App, error) {
	offers, err := models.Load()
	if err != nil {
		return nil, err
	}
	questions, err := bank.Load()
	if err != nil {
		return nil, err
	}
	a := &App{dir: dir, version: version, bank: questions, offers: offers}
	if err := errors.Join(instance.PurgeCaches(dir, version), engine.Purge(dir)); err != nil {
		log.Printf("cleaning older builds: %v", err) // tried again at the next start
	}
	cache, err := instance.CacheDir(dir, version)
	if err != nil {
		log.Printf("cache folder: %v", err) // the sandbox works without it, more slowly
	}
	a.box = sandbox.Open(sandbox.Config{CacheDir: cache})
	a.bench = measure.New(measure.Deps{Engine: starter{a}, Bank: asker{questions}, Box: a.box, RAMFreeMiB: hardware.RAMFreeMiB, Cards: hardware.Cards})
	a.launcher = &launch.Launcher{Engine: launch.LlamaCPP{}, LogPath: a.logFile("launch"), Help: launch.EngineHelp}
	if err := a.open(a.deps()); err != nil {
		a.box.Close()
		return nil, err
	}
	go a.machine(context.Background(), 0) // the first page finds it ready
	return a, nil
}

// open opens the store and prepares the runner, which publishes to the pages.
func (a *App) open(d trial.Deps) error {
	s, err := store.Open(DatabasePath(a.dir))
	if err != nil {
		return err
	}
	a.store, a.servers = s, map[string]string{}
	if _, err := s.Setting(keySpeed, &a.bps); err != nil {
		log.Printf("speed of the network: %v", err)
	}
	if a.runner, err = trial.New(s, d); err != nil {
		s.Close()
		return err
	}
	events, leave := a.runner.Subscribe()
	a.leave = leave
	go func() {
		for e := range events {
			switch v := e.Data.(type) {
			case api.Run:
				if v.Fault != nil {
					a.remember(v.Fault)
				}
				a.SendRun(v)
			case api.Live:
				a.SendLive(v)
			case fault.Fault:
				a.remember(&v)
				a.SendNotice(v)
			}
		}
	}()
	return nil
}

// Close stops the trial, which can be resumed, and the launched model.
func (a *App) Close() error {
	a.runner.Stop()
	err := a.launcher.Stop()
	a.leave()
	if a.bench != nil {
		err = errors.Join(err, a.bench.Close())
	}
	if a.box != nil {
		err = errors.Join(err, a.box.Close())
	}
	return errors.Join(err, a.store.Close())
}

// Busy tells whether something runs that the end of the program would stop.
func (a *App) Busy() bool { return a.testing() || a.launcher.State().Running }

func (a *App) testing() bool {
	state := a.runner.Run().State
	return state == "running" || state == "stopping"
}

func (a *App) logFile(name string) string { return filepath.Join(a.dir, name+".log") }

// remember keeps the last fault for the report of a problem.
func (a *App) remember(f *fault.Fault) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.last = f
}

// failed remembers an error of ours before the page gets it.
func (a *App) failed(err error) error {
	if err != nil {
		a.remember(fault.Of(err))
	}
	return err
}

// machine gives the last reading of the PC when it is younger than maxAge, or reads again. A reading that does not end is left
// behind, and no other one starts until it does.
func (a *App) machine(ctx context.Context, maxAge time.Duration) hardware.Machine {
	folder := a.settings().Folder
	a.mu.Lock()
	if !a.readAt.IsZero() && time.Since(a.readAt) < maxAge {
		defer a.mu.Unlock()
		return a.pc
	}
	if a.reading == nil {
		done := make(chan struct{})
		a.reading = done
		go func() {
			begin, unread := time.Now(), []string{}
			m := hardware.Diagnose(context.Background(), folder, func(source, _ string, err error) {
				if err != nil {
					unread = append(unread, source+": "+err.Error())
				}
			})
			log.Printf("PC read in %.1f s: %s", time.Since(begin).Seconds(), m.Line())
			found := models.Scan([]string{folder})
			a.mu.Lock()
			defer a.mu.Unlock()
			if !slices.Equal(unread, a.told) { // a PC without an NVIDIA card says it each time
				a.told = unread
				log.Printf("not read on this PC: %s", cmp.Or(strings.Join(unread, "; "), "nothing"))
			}
			a.pc, a.found, a.readAt, a.reading = m, found, time.Now(), nil
			close(done)
		}()
	}
	done := a.reading
	a.mu.Unlock()
	select {
	case <-done:
	case <-ctx.Done():
	case <-time.After(pcTimeout):
		log.Printf("the reading of the PC does not end")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.readAt.IsZero() {
		return hardware.Machine{OS: runtime.GOOS, Threads: runtime.NumCPU(), RAMTotalMiB: -1, RAMFreeMiB: -1, DiskFreeMiB: -1, CardsUnread: true}
	}
	return a.pc
}

// hosts are all the addresses that the program may contact: nothing else leaves the PC.
func hosts(goos string) []string {
	list := []string{"github.com", "release-assets.githubusercontent.com", "huggingface.co", "*.hf.co"}
	if goos == "windows" {
		list = append(list, "files.pythonhosted.org")
	}
	return list
}

func (a *App) PC(ctx context.Context, again bool) (api.PC, error) {
	age := pcAge
	if again {
		age = 0
	}
	m := a.machine(ctx, age)
	a.forgetGone()
	present, err := a.present()
	if err != nil {
		return api.PC{}, a.failed(err)
	}
	pc := api.PC{Machine: m, Present: present, Folder: a.settings().Folder, Hosts: hosts(runtime.GOOS), Version: a.version, Warnings: hardware.Busy(m)}
	alone := trial.KeepMiB(api.Need{}, m)
	pc.FitsMiB, pc.Where = models.FitsMiB(m, 8192, alone)
	for i := range pc.Warnings {
		if f := &pc.Warnings[i]; f.Code == "card.busy" && f.Params["card"] == m.Best().Name && m.Best().FreeMiB >= 0 {
			held(f, m, 8192, alone)
		}
	}
	return pc, nil
}

// present lists the models on this PC: those the program downloaded, wherever they are, then the others of the folder.
func (a *App) present() ([]api.Present, error) {
	owned, err := a.owned()
	if err != nil {
		return nil, err
	}
	out := []api.Present{}
	seen := map[string]bool{} // paths
	for id, files := range owned {
		p := api.Present{ID: id, Name: a.name(id), Ours: true}
		for _, f := range files {
			p.SizeMiB += int(f.Size >> 20)
			seen[filepath.Clean(f.Path)] = true
		}
		out = append(out, p)
	}
	a.mu.Lock()
	found := a.found
	a.mu.Unlock()
	for _, f := range append(slices.Clone(found), a.added(a.changes())...) {
		if path := filepath.Clean(f.Paths[0]); !seen[path] {
			seen[path] = true
			out = append(out, api.Present{ID: f.Offer.ID, Name: f.Offer.Name, SizeMiB: int(f.Offer.DownloadBytes() >> 20)})
		}
	}
	slices.SortFunc(out, func(x, y api.Present) int {
		if x.Ours != y.Ours {
			if x.Ours {
				return -1
			}
			return 1
		}
		return compareFold(x.Name, y.Name)
	})
	return out, nil
}

// owned groups by model the files that the program downloaded and that are still there.
func (a *App) owned() (map[string][]store.File, error) {
	files, err := a.store.Files()
	if err != nil {
		return nil, err
	}
	out := map[string][]store.File{}
	for _, f := range files {
		if info, err := os.Stat(f.Path); err == nil && info.Size() == f.Size {
			out[f.ModelID] = append(out[f.ModelID], f)
		}
	}
	return out, nil
}

// forgetGone takes the files deleted by hand out of the table: what another program puts there later is not ours. A folder of
// models that is missing or empty may be a disk that is not plugged in: its files stay in the table.
func (a *App) forgetGone() {
	files, err := a.store.Files()
	if err != nil {
		log.Print(err)
	}
	folder := a.settings().Folder
	for _, f := range files {
		if _, err := os.Lstat(f.Path); !errors.Is(err, os.ErrNotExist) {
			continue
		}
		_, err := os.Stat(filepath.Dir(f.Path))
		if in, _ := os.ReadDir(folder); err == nil || len(in) > 0 && strings.HasPrefix(f.Path, filepath.Clean(folder)+string(filepath.Separator)) {
			if err := a.store.RemoveFile(f.Path); err != nil {
				log.Print(err)
			}
		}
	}
}

// name is the one of the list, or the id of a model that is not in it any more.
func (a *App) name(id string) string {
	if i := slices.IndexFunc(a.offers, func(o models.Offer) bool { return o.ID == id }); i >= 0 {
		return a.offers[i].Name
	}
	return id
}

// ModelName is the name of a model of the list, or of a file of the user.
func (a *App) ModelName(id string) string {
	for _, f := range a.added(a.changes()) {
		if f.Offer.ID == id {
			return f.Offer.Name
		}
	}
	return a.name(id)
}

func (a *App) settings() api.Settings {
	s := api.Settings{}
	if _, err := a.store.Setting(keySettings, &s); err != nil {
		log.Printf("settings: %v", err)
	}
	if s.Folder == "" {
		s.Folder = defaultFolder(a.dir)
	}
	return s
}

func defaultFolder(dir string) string { return filepath.Join(dir, "models") }

func (a *App) Settings(context.Context) (api.Settings, error) { return a.settings(), nil }

// SetSettings creates the folder of the models when it is not there, and refuses one where nothing can be written.
func (a *App) SetSettings(ctx context.Context, s api.Settings) (api.Settings, error) {
	if s.Folder == "" {
		s.Folder = defaultFolder(a.dir)
	}
	moved := s.Folder != a.settings().Folder
	if moved {
		if gone(s.Folder) {
			return s, fault.New("disk.gone", nil)
		}
		if err := writable(s.Folder); err != nil {
			return s, fault.New("path.wrong", withoutPath(err), "why", "unwritable")
		}
	}
	if err := a.store.SetSetting(keySettings, s); err != nil {
		return s, a.failed(err)
	}
	if moved {
		a.machine(ctx, 0) // the free room is the one of this disk
	}
	return s, nil
}

// gone tells whether the folder is on a disk that is not plugged in.
func gone(folder string) bool {
	_, err := hardware.DiskFreeMiB(folder)
	return errors.Is(err, hardware.ErrUnplugged)
}

func (a *App) Folder(_ context.Context, path string) (api.Folder, error) {
	f := api.Folder{Path: cmp.Or(path, a.settings().Folder)}
	free, err := hardware.DiskFreeMiB(f.Path)
	if errors.Is(err, hardware.ErrUnplugged) {
		f.Fault = fault.New("disk.gone", nil)
	}
	f.FreeMiB, f.Small = free, free >= 0 && free < models.DiskSmallMiB
	return f, nil
}

func (a *App) CanPick() bool { return pick.Can() }

// Pick opens one window at a time: a second one would hide the first.
func (a *App) Pick(ctx context.Context, ask api.Ask) (string, error) {
	if !a.picking.CompareAndSwap(false, true) {
		return "", fault.New("pick.open", nil)
	}
	defer a.picking.Store(false)
	path, err := pick.Open(ctx, ask.What, ask.Start, ask.Title)
	if err != nil && ctx.Err() == nil {
		return "", a.failed(fault.New("pick.failed", err))
	}
	return path, err
}

func writable(folder string) error {
	if err := os.MkdirAll(folder, 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(folder, ".omnitalon-*")
	if err != nil {
		return err
	}
	return errors.Join(f.Close(), os.Remove(f.Name()))
}

// withoutPath keeps the reason alone: the server logs it, and a path holds the name of the user.
func withoutPath(err error) error {
	if e, ok := errors.AsType[*fs.PathError](err); ok {
		return e.Err
	}
	return err
}

func (a *App) need() (api.Need, error) {
	var n api.Need
	_, err := a.store.Setting(keyNeed, &n)
	return n, err
}

func (a *App) Need(context.Context) (api.Need, error) {
	n, err := a.need()
	return n, a.failed(err)
}

func (a *App) SetNeed(_ context.Context, n api.Need) (api.Need, error) {
	return n, a.failed(a.store.SetSetting(keyNeed, n))
}

func (a *App) Run(context.Context) (api.Run, error) { return a.runner.Run(), nil }

func (a *App) StopRun(context.Context) (api.Run, error) {
	a.runner.Stop()
	return a.runner.Run(), nil
}

func (a *App) ResumeRun(context.Context) (api.Run, error) {
	if err := a.launcher.Stop(); err != nil { // it would share the card with the measures
		return a.runner.Run(), a.failed(err)
	}
	err := a.runner.Resume()
	return a.runner.Run(), a.failed(err)
}

func (a *App) AbandonRun(context.Context) (api.Run, error) {
	err := a.runner.Abandon()
	return a.runner.Run(), a.failed(err)
}

func (a *App) Trials(context.Context) ([]api.Trial, error) {
	list, err := a.runner.Trials()
	return list, a.failed(err)
}

// StartRun reads the PC again, so that the plan is the one that the trial can hold.
func (a *App) StartRun(ctx context.Context) (api.Run, error) {
	if a.testing() || a.runner.Run().State == "paused" {
		return a.runner.Run(), fault.New("trial.open", nil)
	}
	if err := a.launcher.Stop(); err != nil {
		return a.runner.Run(), a.failed(err)
	}
	a.machine(ctx, 0)
	plan, err := a.Plan(ctx)
	if err == nil {
		err = a.begin(plan)
	}
	return a.runner.Run(), a.failed(err)
}

func (a *App) begin(plan api.Plan) error {
	if err := a.runner.Start(plan.Need, plan); err != nil {
		return err
	}
	c := a.changes()
	c.Keep = nil // the next plan starts from the advice again
	return a.store.SetSetting(keyChanges, c)
}
