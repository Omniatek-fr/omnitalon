package app

import (
	"context"
	"io"
	"maps"
	"net"
	"net/http"
	"os"
	"slices"
	"strconv"
	"sync"

	"github.com/Omniatek-fr/omnitalon/internal/api"
	"github.com/Omniatek-fr/omnitalon/internal/bank"
	"github.com/Omniatek-fr/omnitalon/internal/fault"
	"github.com/Omniatek-fr/omnitalon/internal/launch"
	"github.com/Omniatek-fr/omnitalon/internal/models"
	"github.com/Omniatek-fr/omnitalon/internal/server"
	"github.com/Omniatek-fr/omnitalon/internal/trial"
	"github.com/Omniatek-fr/omnitalon/internal/trial/demo"
)

// Demo is the program with invented models, on an invented PC: the real screens, the real trial and the real store, in a
// temporary folder, without any engine, download or file of the user.
type Demo struct {
	*App
	bench *demo.Bench

	mu   sync.Mutex
	chat *http.Server // the page of the launched model
	on   api.Launched
}

var _ server.Core = (*Demo)(nil)

// OpenDemo starts a demo. pace is demo.Pace, or 0 for a trial without any wait.
func OpenDemo(version string, pace float64) (*Demo, error) {
	dir, err := os.MkdirTemp("", "omnitalon-demo-")
	if err != nil {
		return nil, err
	}
	deps := demo.Deps(pace)
	d := &Demo{App: &App{dir: dir, version: version, offers: demo.Offers(), bank: &bank.Bank{Version: "demo"}, launcher: &launch.Launcher{}}, bench: deps.Bench.(*demo.Bench)}
	if err := d.open(deps); err != nil {
		os.RemoveAll(dir)
		return nil, err
	}
	return d, nil
}

// Close removes the folder.
func (d *Demo) Close() error {
	d.StopLaunch(context.Background())
	err := d.App.Close()
	if err == nil {
		err = os.RemoveAll(d.dir)
	}
	return err
}

func (d *Demo) Busy() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.on.Running || d.testing()
}

func (d *Demo) PC(context.Context, bool) (api.PC, error) {
	pc := demo.PC()
	pc.Version, pc.Folder, pc.Hosts = d.version, d.settings().Folder, hosts("windows")
	present, err := d.models(nil)
	pc.Present = present
	return pc, err
}

// Folder looks at the real folder, and gives it the room of the invented disk, as the plan does.
func (d *Demo) Folder(ctx context.Context, path string) (api.Folder, error) {
	f, err := d.App.Folder(ctx, path)
	if f.FreeMiB >= 0 {
		f.FreeMiB, f.Small = demo.Machine().DiskFreeMiB, false
	}
	return f, err
}

// models lists what the trials pretended to download; ids limits the list when it is not nil.
func (d *Demo) models(ids []string) ([]api.Present, error) {
	files, err := d.store.Files()
	out := []api.Present{}
	for _, f := range files {
		if ids == nil || slices.Contains(ids, f.ModelID) {
			out = append(out, api.Present{ID: f.ModelID, Name: d.name(f.ModelID), SizeMiB: int(f.Size >> 20), Ours: true})
		}
	}
	return out, err
}

// fits tells whether an invented model still leaves the amount that the need keeps. The one with experts always overflows.
func (d *Demo) fits(o models.Offer, need api.Need) bool {
	m := demo.Machine()
	need.Processor = false // the invented models are on the card in any case
	return o.Experts || models.Fits(m, o, ctxOf(api.Need{}), trial.KeepMiB(need, m)).Code != "no"
}

// Keep does not look at the need, as fits: the cost of the context of an invented model is not known.
func (d *Demo) Keep(context.Context, api.Need) (api.Keep, error) {
	return keepOf(demo.Machine(), api.Need{}, d.offers), nil
}

func (d *Demo) Plan(context.Context) (api.Plan, error) {
	need, err := d.need()
	if err != nil {
		return api.Plan{}, err
	}
	if need.Need == "" {
		return api.Plan{}, fault.New("need.missing", nil)
	}
	p := demo.Plan(complete(need, d.settings().Lang))
	p.Models = slices.DeleteFunc(p.Models, func(x api.Planned) bool { return !d.fits(x.Offer, need) })
	c := d.changes()
	for _, f := range d.added(c) {
		p.Models = append(p.Models, api.Planned{Offer: f.Offer, Fit: "card", NeedMiB: f.Offer.WeightsMiB() + 1500, OnDisk: true, LangOK: true})
	}
	present, err := d.models(nil)
	p.Room.NeedMiB = 0
	for i := range p.Models {
		x := &p.Models[i]
		x.Removed, x.Spare = false, false
		if slices.ContainsFunc(present, func(m api.Present) bool { return m.ID == x.Offer.ID }) {
			x.OnDisk, x.DownloadS = true, 0
		}
	}
	choose(p.Models, p.Need.Formula, c.Keep)
	kept := 0
	for _, x := range p.Models {
		if !x.Removed {
			kept++
			if !x.OnDisk && !x.Spare {
				p.Room.NeedMiB += x.Offer.WeightsMiB()
			}
		}
	}
	if kept == 0 {
		p.Problems = append(p.Problems, *fault.New("plan.empty", nil))
	}
	return p, err
}

// AddModel gives an invented behavior to a real file, which is not started.
func (d *Demo) AddModel(ctx context.Context, path string) (api.Plan, error) {
	f, err := models.Find(path)
	if err != nil {
		return api.Plan{}, fault.New("path.wrong", withoutPath(err), "why", "model")
	}
	if d.testing() {
		return api.Plan{}, fault.New("trial.open", nil)
	}
	profiles := maps.Clone(d.bench.Profiles)
	profiles[f.Offer.ID] = demo.Profile{SizeMiB: f.Offer.WeightsMiB(), Read: 2100, Write: 61, Right: 0.8}
	d.bench.Profiles = profiles
	c := d.changes()
	c.Added = append(c.Added, f.Paths[0])
	return d.keep(ctx, c, f.Offer.ID, true)
}

func (d *Demo) RemoveModel(ctx context.Context, id string) (api.Plan, error) {
	return d.keep(ctx, d.changes(), id, false)
}

func (d *Demo) RestoreModel(ctx context.Context, id string) (api.Plan, error) {
	c := d.changes()
	if slices.ContainsFunc(d.offers, func(o models.Offer) bool { return o.ID == id }) {
		delete(c.Keep, id)
		if err := d.store.SetSetting(keyChanges, c); err != nil {
			return api.Plan{}, err
		}
		return d.Plan(ctx)
	}
	return d.keep(ctx, c, id, true)
}

func (d *Demo) keep(ctx context.Context, c changes, id string, keep bool) (api.Plan, error) {
	if c.Keep == nil {
		c.Keep = map[string]bool{}
	}
	c.Keep[id] = keep
	if err := d.store.SetSetting(keyChanges, c); err != nil {
		return api.Plan{}, err
	}
	return d.Plan(ctx)
}

func (d *Demo) StartRun(ctx context.Context) (api.Run, error) {
	d.StopLaunch(ctx)
	plan, err := d.Plan(ctx)
	if err == nil {
		err = d.begin(plan)
	}
	return d.runner.Run(), err
}

func (d *Demo) Answer(_ context.Context, id int64) (api.Answer, error) {
	a, err := d.runner.Answer(id)
	return a, missing(err)
}

const demoChat = `<!doctype html><html lang="en"><meta charset="utf-8"><title>Omnitalon demo</title>
<body style="font-family:system-ui;max-width:40rem;margin:15vh auto;padding:0 1rem;line-height:1.5">
<h1>Demo</h1><p>Here opens the chat page of llama.cpp, with the model that the trial chose. The demo has no model.</p>
<p lang="fr">Ici s’ouvre la page de discussion de llama.cpp, avec le modèle choisi par l’essai. La démonstration n’a pas de modèle.</p></body></html>`

func (d *Demo) Launch(_ context.Context, id int64) (api.Launched, error) {
	if d.testing() {
		return api.Launched{}, fault.New("trial.running", nil)
	}
	t, err := d.target(id)
	if err != nil {
		return api.Launched{}, err
	}
	d.StopLaunch(context.Background())
	var ln net.Listener
	port := launch.FirstPort
	for ; port <= launch.LastPort; port++ {
		if ln, err = net.Listen("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(port))); err == nil {
			break
		}
	}
	if err != nil {
		return api.Launched{}, fault.New("engine.start", err, "reason", "port")
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.chat = &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		io.WriteString(w, demoChat)
	})}
	go d.chat.Serve(ln)
	base := "http://127.0.0.1:" + strconv.Itoa(port)
	d.on = api.Launched{Running: true, Model: t.Model, ChatURL: base + "/", APIURL: base + "/v1"}
	return d.on, nil
}

func (d *Demo) StopLaunch(context.Context) (api.Launched, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.chat != nil {
		d.chat.Close()
	}
	d.chat, d.on = nil, api.Launched{}
	return d.on, nil
}

func (d *Demo) Launched(context.Context) (api.Launched, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.on, nil
}

// Report describes the invented PC, with the real trials of the demo.
func (d *Demo) Report(ctx context.Context) (string, error) {
	s, m := d.source(), demo.Machine()
	s.Invented, s.Testing = &m, d.testing()
	l, _ := d.Launched(ctx)
	s.Now = d.now(l)
	return d.build(ctx, s)
}

// SaveReport writes nothing, as Shortcut.
func (d *Demo) SaveReport(context.Context) (string, error) { return "(demo) omnitalon-report.txt", nil }

// Dir is the temporary folder: its log goes there.
func (d *Demo) Dir() string { return d.dir }

// Shortcut writes nothing: the demo leaves no trace on the desktop.
func (d *Demo) Shortcut(_ context.Context, id int64) (string, error) {
	t, err := d.target(id)
	return "(demo) Omnitalon - " + t.Name, err
}

func (d *Demo) Cleanup(_ context.Context, ids []string, confirm bool) ([]api.Present, error) {
	if ids == nil {
		ids = []string{}
	}
	list, err := d.models(ids)
	if err != nil || !confirm {
		return list, err
	}
	files, err := d.store.Files()
	for _, f := range files {
		if err == nil && slices.Contains(ids, f.ModelID) {
			err = d.store.RemoveFile(f.Path)
		}
	}
	return list, err
}
