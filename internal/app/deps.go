package app

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Omniatek-fr/omnitalon/internal/bank"
	"github.com/Omniatek-fr/omnitalon/internal/chat"
	"github.com/Omniatek-fr/omnitalon/internal/engine"
	"github.com/Omniatek-fr/omnitalon/internal/engine/fetch"
	"github.com/Omniatek-fr/omnitalon/internal/engine/llamacpp"
	"github.com/Omniatek-fr/omnitalon/internal/engine/proto"
	"github.com/Omniatek-fr/omnitalon/internal/fault"
	"github.com/Omniatek-fr/omnitalon/internal/hardware"
	"github.com/Omniatek-fr/omnitalon/internal/instance"
	"github.com/Omniatek-fr/omnitalon/internal/measure"
	"github.com/Omniatek-fr/omnitalon/internal/models"
	"github.com/Omniatek-fr/omnitalon/internal/scoring"
	"github.com/Omniatek-fr/omnitalon/internal/store"
	"github.com/Omniatek-fr/omnitalon/internal/trial"
)

type storeFile = store.File

// engineBuild is the number of engine.Build: the list hides the models that need a later one.
var engineBuild, _ = strconv.Atoi(strings.TrimPrefix(engine.Build, "b"))

// deps gives a trial the real packages.
func (a *App) deps() trial.Deps {
	interval, paired := trial.Statistics(a.box)
	return trial.Deps{
		EngineName: EngineName,
		ListDate:   models.Date(),
		Variants:   a.variants,
		Install: func(ctx context.Context, variant string, p trial.Progress) error {
			_, err := a.install(ctx, variant, p)
			return err
		},
		Prove:    a.prove,
		Download: a.download,
		Facts: func(o models.Offer, paths []string) trial.FileFacts {
			meta, err := models.ReadGGUF(paths[0])
			if err != nil { // deleted since, or damaged: the start says it
				log.Printf("header of %s: %v", o.ID, withoutPath(err))
				return trial.FileFacts{}
			}
			return trial.FileFacts{Blocks: meta.Blocks, MTP: meta.MTP}
		},
		Bench:     a.bench,
		Bank:      a.questions,
		Machine:   func(ctx context.Context) hardware.Machine { return a.machine(ctx, 10*time.Second) },
		Sample:    hardware.Sample,
		Interval:  interval,
		Paired:    paired,
		KeepAwake: keepAwake,
	}
}

func keepAwake() func() {
	release, err := instance.KeepAwake()
	if err != nil {
		log.Printf("the PC may sleep during the trial: %v", err)
		return func() {}
	}
	return release
}

// variants lists the builds of the engine to try. A Linux without any card needs no look at Vulkan.
func (a *App) variants(m hardware.Machine) []string {
	var out []string
	for _, v := range engine.Variants(m) {
		if v == engine.CPU || len(m.Cards) > 0 || runtime.GOOS != "linux" {
			out = append(out, string(v))
		}
	}
	return out
}

// install puts a variant in place and gives its llama-server. p may be nil.
func (a *App) install(ctx context.Context, variant string, p trial.Progress) (engine.Installed, error) {
	in, err := engine.InstallVariant(ctx, a.dir, engine.Variant(variant), a.timed(p))
	if err == nil {
		a.mu.Lock()
		a.servers[variant] = in.Server
		a.mu.Unlock()
	}
	return in, err
}

// timed adds the speed to the progress of an archive.
func (a *App) timed(p trial.Progress) fetch.Progress {
	if p == nil {
		return nil
	}
	var begin time.Time
	first := int64(0)
	return func(done, total int64) {
		if begin.IsZero() {
			begin, first = time.Now(), done // what was there before
		}
		speed := int64(-1)
		if s := time.Since(begin).Seconds(); s > 1 && done > first {
			speed = int64(float64(done-first) / s)
			if done == total {
				a.heard(speed, false)
			}
		}
		p(done, total, speed)
	}
}

func (a *App) prove(ctx context.Context, variant string) error {
	in, err := a.install(ctx, variant, nil)
	if err != nil {
		return err
	}
	tiny, err := engine.InstallTiny(ctx, a.dir)
	if err != nil {
		return err
	}
	return engine.Prove(ctx, &in, tiny)
}

// download gives the files of a model. A file that was there before the program came is never replaced nor counted as ours.
func (a *App) download(ctx context.Context, o models.Offer, p trial.Progress) (paths []string, ours bool, err error) {
	a.forgetGone()
	files, err := a.files(a.changes())
	if err != nil {
		return nil, false, err
	}
	if paths := files[o.ID]; paths != nil {
		return paths, a.mine(paths), nil
	}
	if o.Repo == "" {
		return nil, false, fault.New("model.missing", nil, "model", o.Name)
	}
	folder := a.settings().Folder
	if gone(folder) {
		return nil, false, fault.New("disk.gone", nil)
	}
	var begun []string
	if _, err := a.store.Setting(keyDownloads, &begun); err != nil {
		return nil, false, err
	}
	for _, f := range o.Files {
		dest := models.Dest(folder, o, f)
		// A file of another size is refused before anything is fetched. One of the right size is used when its digest is right.
		if info, err := os.Stat(dest); err == nil && info.Size() != f.Size && !a.mine([]string{dest}) {
			return nil, false, fault.New("model.download", errors.New("another file has its name"), "reason", "exists", "file", f.Path)
		}
		if !slices.Contains(begun, dest) {
			begun = append(begun, dest)
		}
	}
	if err := a.store.SetSetting(keyDownloads, begun); err != nil {
		return nil, false, err
	}
	speed := int64(0)
	paths, err = models.Download(ctx, folder, o, func(done, total, bytesPerSec int64) {
		if bytesPerSec > 0 {
			speed = bytesPerSec
		}
		p(done, total, bytesPerSec)
	}, models.Guard{
		Ours: func(path string) bool { return a.mine([]string{path}) },
		// Each file goes to the table as soon as it is there, even when the others do not follow: the program may delete it later.
		Placed: func(path string, f models.File) error {
			return a.store.AddFile(storeFile{Path: path, ModelID: o.ID, SHA256: f.SHA256, Size: f.Size})
		},
	})
	if speed > 0 {
		a.heard(speed, false)
	}
	if err != nil {
		return nil, false, err
	}
	begun = slices.DeleteFunc(begun, func(p string) bool { return slices.Contains(paths, p) }) // it holds only downloads that did not end
	return paths, a.mine(paths), a.store.SetSetting(keyDownloads, begun)
}

// mine tells whether the program downloaded all these files, and nothing changed their size since.
func (a *App) mine(paths []string) bool {
	files, err := a.store.Files()
	if err != nil {
		return false
	}
	for _, p := range paths {
		info, err := os.Lstat(p)
		if err != nil || !info.Mode().IsRegular() {
			return false
		}
		if !slices.ContainsFunc(files, func(f store.File) bool {
			return filepath.Clean(f.Path) == filepath.Clean(p) && f.Size == info.Size()
		}) {
			return false
		}
	}
	return true
}

// questions tells a trial which questions a need has.
func (a *App) questions(need, lang string) trial.Bank {
	b := trial.Bank{Version: a.bank.Version, Print: a.bank.Fingerprint(lang), Families: map[string]string{}}
	for _, q := range a.bank.Questions {
		b.Families[q.ID] = q.Family
	}
	for _, q := range a.bank.ForNeed(need) {
		b.All = append(b.All, q.ID)
	}
	for _, q := range a.bank.Triage(need) {
		b.Triage = append(b.Triage, q.ID)
	}
	return b
}

// asker gives the bench the questions of the bank.
type asker struct{ bank *bank.Bank }

func (x asker) Question(id, lang string) (measure.Asked, error) {
	q, ok := x.bank.Get(id)
	if !ok {
		return measure.Asked{}, fmt.Errorf("the bank has no question %q", id)
	}
	messages, err := q.Messages(lang)
	if err != nil {
		return measure.Asked{}, err
	}
	asked := measure.Asked{Messages: messages, Tools: q.Tools(lang), MaxSteps: q.MaxSteps(), MaxTokens: q.MaxTokens(false),
		Item: func(answer json.RawMessage) scoring.Item { return q.Item(lang, answer) }}
	for _, r := range q.Results(lang) {
		asked.Results = append(asked.Results, chat.ToolResult{Name: r.Name, When: r.When, Result: r.Result})
	}
	return asked, nil
}

// EngineArgsVariable names an environment variable for the developers: options of llama-server added to every start of a trial,
// before those that are measured. "--threads 4" leaves the other cores to a shared machine.
const EngineArgsVariable = "OMNITALON_ENGINE_ARGS"

// starter starts llama-server for the bench.
type starter struct{ app *App }

var noMemory = regexp.MustCompile(`(?i)out of (?:device |host |video )?memory|OutOfDeviceMemory|OutOfHostMemory|unable to allocate|failed to allocate|cannot allocate memory|insufficient memory|signal: killed`)

// Start gives the fault of the model when it does not fit or does not start. A dense model that leaves layers outside the card
// is refused with model.memory: the trial then tries it with a compressed cache.
func (s starter) Start(ctx context.Context, c measure.Config) (*measure.Server, error) {
	s.app.mu.Lock()
	bin := s.app.servers[c.Variant]
	s.app.mu.Unlock()
	if bin == "" {
		in, err := s.app.install(ctx, c.Variant, nil)
		if err != nil {
			return nil, fmt.Errorf("engine %s: %w", c.Variant, errors.New(err.Error())) // ours, not the model's
		}
		bin = in.Server
	}
	for _, f := range c.Files {
		if _, err := os.Stat(f); err != nil {
			return nil, fault.New("model.missing", withoutPath(err), "model", s.app.name(c.ModelID))
		}
	}
	think := "off"
	if c.Think {
		think = "on"
	}
	job := proto.Job{ID: "trial", Engine: proto.Engine{Kind: "llamacpp", ServerPath: bin}, Model: proto.Model{Path: c.Files[0]},
		Settings: proto.Settings{Ctx: c.Ctx, Parallel: 1, Think: think, Sampling: c.Sampling, KeepMiB: cmp.Or(c.FitMiB, c.KeepMiB),
			ExtraArgs: slices.Concat(strings.Fields(os.Getenv(EngineArgsVariable)), engine.Variant(c.Variant).Options(), c.Args)}}
	srv, err := llamacpp.Start(ctx, job, s.app.logFile("engine"))
	if err != nil {
		if ctx.Err() != nil {
			return nil, context.Cause(ctx)
		}
		return nil, startFault(err, c.Variant)
	}
	text := srv.Log()
	info := srv.Info(ctx)
	cards, _, known := llamacpp.Placed(text)
	if c.Variant != string(engine.CPU) && s.app.overflows(c, info, cards) {
		if err := srv.Stop(); err != nil {
			return nil, err
		}
		return nil, fault.New("model.memory", nil, "layers", info.CardLayers, "of", info.TotalLayers)
	}
	stop := func() error {
		if how := srv.Ended(); how != "" { // its log goes with the next start
			log.Printf("the engine stopped on its own, %s, end of its log:\n%s", how, strings.Join(srv.LogTail(), "\n"))
		}
		return srv.Stop()
	}
	return &measure.Server{URL: srv.BaseURL, Log: srv.LogPath, Command: srv.CommandLine, Info: measure.Info(info),
		Placed: measure.Placed{Known: known, Cards: cards}, Stop: stop}, nil
}

// startFault reads why a start failed. An error of the PC, and not of the model, is not a fault.
func startFault(err error, variant string) error {
	se, ok := errors.AsType[*llamacpp.StartError](err)
	if !ok {
		return err
	}
	switch {
	case noMemory.MatchString(se.Error()):
		if variant == string(engine.CPU) {
			return fault.New("model.ram", err)
		}
		return fault.New("model.memory", err)
	case len(se.LogTail) == 0 && se.Code == llamacpp.CodeStart, strings.HasPrefix(se.Reason, "another program answers"):
		return err // no engine was started: a port, a file, an antivirus
	}
	return fault.New(se.Code, err, "variant", variant)
}

// overflows tells whether a part of a model that must be on the card stayed out of it. A dense model must have every layer
// there, the experts of the others may stay in the memory of the PC. On a Mac nothing may: it is the same memory, and the
// processor would only slow the card down.
func (a *App) overflows(c measure.Config, info llamacpp.Info, cards map[string]float64) bool {
	a.mu.Lock()
	best := a.pc.Best()
	a.mu.Unlock()
	if best == nil {
		return false
	}
	left, mac := info.CardLayers >= 0 && info.CardLayers < info.TotalLayers, best.Kind == hardware.Unified
	if !left && !mac {
		return false
	}
	experts, weights := a.weights(c)
	if left {
		return mac || !experts
	}
	placed := 0.0
	for _, mib := range cards {
		placed += mib
	}
	return experts && placed > 0 && placed < 0.9*float64(weights) // the layers count as placed even when their experts are not
}

// weights gives the size of a model in memory, and whether it has experts.
func (a *App) weights(c measure.Config) (experts bool, mib int) {
	for _, o := range a.offers {
		if o.ID == c.ModelID {
			return o.Experts, o.WeightsMiB()
		}
	}
	f, err := models.Find(c.Files[0])
	return err == nil && f.Offer.Experts, f.Offer.WeightsMiB()
}
