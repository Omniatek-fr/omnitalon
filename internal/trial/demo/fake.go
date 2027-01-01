// Package demo plays a trial without any model: invented models, answers and speeds, that behave like real ones. It shows the
// whole interface with "omnitalon --demo", and it is the bench of the tests of package trial.
package demo

import (
	"context"
	"fmt"
	"hash/fnv"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Omniatek-fr/omnitalon/internal/api"
	"github.com/Omniatek-fr/omnitalon/internal/choice"
	"github.com/Omniatek-fr/omnitalon/internal/fault"
	"github.com/Omniatek-fr/omnitalon/internal/hardware"
	"github.com/Omniatek-fr/omnitalon/internal/measure"
	"github.com/Omniatek-fr/omnitalon/internal/models"
	"github.com/Omniatek-fr/omnitalon/internal/sandbox"
	"github.com/Omniatek-fr/omnitalon/internal/scoring"
	"github.com/Omniatek-fr/omnitalon/internal/trial"
)

// Pace of the demo: an hour of tests lasts about a minute.
const Pace = 0.02

// Profile is how an invented model behaves with its default settings.
type Profile struct {
	SizeMiB     int
	Read, Write float64 // tokens per second
	Right       float64 // share of the questions it answers right
	Thinks      int     // tokens thought before an answer, when it does
	Lost        bool    // it does not find hidden codes
	Gains       map[string]Gain
	Garbles     []string // variants on which it writes nonsense
}

// Gain is the effect of a setting.
type Gain struct {
	Read, Write float64 // factors
	Right       float64 // added
}

// Bench is a measure.Bench without any engine.
type Bench struct {
	Profiles map[string]Profile
	Pace     float64 // seconds slept for a second of the tests; 0: none

	// For the tests: called before each start and each step. An error is what the bench returns.
	OnLoad func(context.Context, measure.Config) error
	OnPlay func(context.Context, measure.Config, measure.Step) error

	mu     sync.Mutex
	config *measure.Config
	live   measure.Live
}

func hash(parts ...any) float64 {
	h := fnv.New64a()
	fmt.Fprint(h, parts...)
	return float64(h.Sum64()%10007) / 10007
}

// wait sleeps for a time of the tests, and gives the time that it took, or would have.
func (b *Bench) wait(ctx context.Context, seconds float64) (float64, error) {
	if b.Pace == 0 {
		return seconds, ctx.Err()
	}
	seconds *= b.Pace
	select {
	case <-time.After(time.Duration(seconds * float64(time.Second))):
		return seconds, nil
	case <-ctx.Done():
		return 0, ctx.Err()
	}
}

func (b *Bench) now(phase string, tps float64, tokens int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.live = measure.Live{Phase: phase, TPS: tps, Tokens: tokens}
}

func (b *Bench) Live() measure.Live {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.live
}

func (b *Bench) Close() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.config, b.live = nil, measure.Live{}
	return nil
}

func (b *Bench) current() *measure.Config {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.config
}

func (b *Bench) Load(ctx context.Context, c measure.Config) (measure.Loaded, error) {
	if b.OnLoad != nil {
		if err := b.OnLoad(ctx, c); err != nil {
			return measure.Loaded{}, err
		}
	}
	b.now("load", 0, 0)
	size := b.Profiles[c.ModelID].SizeMiB
	took, err := b.wait(ctx, 4+float64(size)/1500)
	if err != nil {
		return measure.Loaded{}, err
	}
	b.mu.Lock()
	b.config, b.live = &c, measure.Live{}
	b.mu.Unlock()
	card := Machine().Cards[0]
	l := measure.Loaded{LoadS: took, Ctx: c.Ctx, CtxTrain: 262144, TotalLayers: 49, CardMiB: map[string]float64{}, RAMFreeMiB: 21000,
		CardUsedMiB: -1, CardFreeMiB: card.FreeMiB, Command: append([]string{"llama-server", "-m", strings.Join(c.Files, " "), "-c", strconv.Itoa(c.Ctx), "--fit-target", strconv.Itoa(c.FitMiB)}, c.Args...)}
	if c.Variant != "cpu" {
		placed := min(size, card.FreeMiB-c.KeepMiB-1500)
		l.OnCard, l.CardLayers, l.CardMiB[card.ID] = true, 49, float64(placed)
		l.CardUsedMiB, l.CardFreeMiB = placed+900+c.Ctx/64, card.FreeMiB-placed-900-c.Ctx/64
	}
	return l, nil
}

func (b *Bench) Play(ctx context.Context, st measure.Step) (measure.Reading, error) {
	var r measure.Reading
	c := b.current()
	if c == nil {
		return r, fmt.Errorf("no model is loaded")
	}
	if b.OnPlay != nil {
		if err := b.OnPlay(ctx, *c, st); err != nil {
			return r, err
		}
	}
	p := b.Profiles[c.ModelID]
	read, write, right := p.Read, p.Write, p.Right
	if c.Variant == "cpu" {
		read, write = read/8, write/4
	}
	for _, name := range c.Settings {
		if g, ok := p.Gains[name]; ok {
			read, write, right = read*g.Read, write*g.Write, right+g.Right
		}
	}
	noise := 1 + 0.01*(hash(c.ModelID, c.Settings, st)-0.5)
	r.ReadTPS, r.WriteTPS = read*noise, write*noise
	r.ReadTokens, r.WriteTokens = 60, 8
	switch st.Kind {
	case measure.Check:
		r.State = passed(!slices.Contains(p.Garbles, c.Variant))
	case measure.Write:
		r.WriteTokens = 256
	case measure.Read:
		r.ReadTokens, _ = strconv.Atoi(st.Item)
		r.WriteTokens = 64
	case measure.Needles:
		n, _ := strconv.Atoi(st.Item)
		found := 1.0
		if p.Lost {
			found = 0.4
		}
		r.ReadTokens, r.WriteTokens, r.State, r.Partial = n*93/100, 60, passed(!p.Lost), &found
	case measure.Question:
		r.ReadTokens, r.WriteTokens = 400, 120+int(360*hash("length", st.Item))
		if c.Think {
			r.ThinkTokens, right = p.Thinks, right+0.05
		}
		// A question is hard for every model, and an answer changes a little from one pass to the next.
		r.State = passed(hash("hard", st.Item)+0.06*(hash(c.ModelID, st.Item, st.Pass)-0.5) < right)
		r.WriteTokens += r.ThinkTokens
	}
	r.TTFTS = float64(r.ReadTokens) / r.ReadTPS
	b.now("read", r.ReadTPS, r.ReadTokens)
	reading, err := b.wait(ctx, r.TTFTS)
	if err != nil {
		return r, err
	}
	writing := 0.0
	if r.ThinkTokens > 0 {
		b.now("think", r.WriteTPS, r.ThinkTokens)
		if writing, err = b.wait(ctx, float64(r.ThinkTokens)/r.WriteTPS); err != nil {
			return r, err
		}
	}
	b.now("write", r.WriteTPS, r.WriteTokens)
	last, err := b.wait(ctx, float64(r.WriteTokens-r.ThinkTokens)/r.WriteTPS)
	r.WallS = reading + writing + last
	return r, err
}

func passed(ok bool) sandbox.State {
	if ok {
		return sandbox.Passed
	}
	return sandbox.Failed
}

const gib = 1 << 30

// Offers lists the invented models.
func Offers() []models.Offer {
	make := func(id, name, quant string, sizeGiB float64, experts bool, reason string) models.Offer {
		return models.Offer{ID: id, Name: name, Quant: quant, Arch: "demo", Repo: "demo/" + id, Experts: experts, CtxTrain: 262144,
			Files:     []models.File{{Path: strings.ReplaceAll(id, "/", "-") + ".gguf", Size: int64(sizeGiB * gib), Role: "weights"}},
			Languages: []string{"fr", "en"}, License: models.License{ID: "apache-2.0", Free: true},
			Sampling: map[string]any{"temperature": 0.7}, Thinking: "switchable", Reason: reason}
	}
	return []models.Offer{
		make("demo-atlas-12b/q4_k_m", "Atlas 12B (demo)", "Q4_K_M", 7.1, false, "balanced"),
		make("demo-boreal-30b/q4_k_m", "Boreal 30B A3B (demo)", "Q4_K_M", 17.6, true, "quality"),
		make("demo-cobalt-4b/q4_k_m", "Cobalt 4B (demo)", "Q4_K_M", 2.6, false, "fast"),
	}
}

// Profiles gives the behavior of the invented models.
func Profiles() map[string]Profile {
	card := map[string]Gain{"ub/1024": {1.18, 1, 0}, "ub/2048": {1.31, 1, 0}, "spec/ngram": {1, 1.07, 0}}
	spill := map[string]Gain{"ub/1024": {1.25, 1, 0}, "ub/2048": {1.52, 1, 0}, "spec/ngram": {1, 1.02, 0}, choice.CacheQ8: {1.02, 1.05, -0.01},
		"threads/8": {1, 1.04, 0}, "threads/16": {0.95, 0.9, 0}, "experts/all": {0.8, 0.85, 0}}
	return map[string]Profile{
		"demo-atlas-12b/q4_k_m":  {SizeMiB: 7270, Read: 1450, Write: 46, Right: 0.9, Thinks: 900, Gains: card},
		"demo-boreal-30b/q4_k_m": {SizeMiB: 18022, Read: 620, Write: 33, Right: 0.95, Thinks: 1200, Gains: spill},
		"demo-cobalt-4b/q4_k_m":  {SizeMiB: 2662, Read: 4100, Write: 118, Right: 0.74, Thinks: 700, Gains: card},
	}
}

// Machine is the invented PC.
func Machine() hardware.Machine {
	return hardware.Machine{OS: "windows", OSVersion: "Windows 11 25H2", CPU: "Demo processor", Threads: 16, RAMTotalMiB: 32768, RAMFreeMiB: 24100, DiskFreeMiB: 412000,
		Cards:    []hardware.Card{{ID: "0000:01:00.0", Name: "Demo card 12 GB", Vendor: "nvidia", Kind: hardware.Dedicated, Source: "demo", TotalMiB: 12282, FreeMiB: 11410, UtilPct: 3, TempC: 41}},
		Programs: []hardware.Program{}, Driver: "demo", CUDA: "13.5", Monitored: true}
}

// PC is the first screen.
func PC() api.PC {
	return api.PC{Machine: Machine(), FitsMiB: 8000, Where: "card", Present: []api.Present{}, Folder: "(demo)", Hosts: []string{}, Version: "demo", Warnings: []fault.Fault{}}
}

// Plan proposes the invented models for a need.
func Plan(need api.Need) api.Plan {
	ctx := map[string]int{"documents": 32768, "code": 32768, "tools": 16384, "reason": 16384}[need.Need]
	ctx = max(ctx, map[string]int{"pages": 32768, "huge": 131072}[need.Length], 8192)
	p := api.Plan{Need: need, Ctx: ctx, Formulas: []api.Estimate{{Formula: "express", TestS: 25 * 60}, {Formula: "full", TestS: 60 * 60}, {Formula: "night", TestS: 4 * 3600}},
		Room: api.Room{FreeMiB: Machine().DiskFreeMiB}, Problems: []fault.Fault{}}
	for i, o := range Offers() {
		m := api.Planned{Offer: o, Fit: "card", NeedMiB: choice.NeedMiB(o.WeightsMiB()), DownloadS: int(o.DownloadBytes() / 50e6), LangOK: true, Spare: need.Formula == "express" && i > 0}
		if o.Experts {
			m.Fit = "spill"
		}
		if !m.Spare {
			p.Room.NeedMiB += int(o.DownloadBytes() >> 20)
		}
		p.Models = append(p.Models, m)
	}
	return p
}

// Bank is a bank of 60 questions without any text.
func Bank(need, lang string) trial.Bank {
	families := map[string][]string{"chat": {"conversation", "instructions", "summary", "multilingual"}, "documents": {"extraction", "summary", "long_context"},
		"code": {"code", "data"}, "tools": {"tools", "extraction", "instructions"}, "reason": {"reasoning", "knowledge"}}[need]
	b := trial.Bank{Version: "demo", Print: "demo-" + need + "-" + lang, Families: map[string]string{}}
	for i := range 60 {
		if len(families) == 0 {
			break
		}
		family := families[i%len(families)]
		id := fmt.Sprintf("%s.demo-%02d", family, i)
		b.All, b.Families[id] = append(b.All, id), family
		if i%5 == 0 {
			b.Triage = append(b.Triage, id)
		}
	}
	return b
}

// Deps is everything a trial needs, without any model, network or card. pace is Pace for the demo, 0 not to wait at all.
func Deps(pace float64) trial.Deps {
	bench := &Bench{Profiles: Profiles(), Pace: pace}
	fetch := func(ctx context.Context, total int64, seconds float64, p trial.Progress) error {
		const parts = 40
		speed := int64(float64(total) / seconds) // the one of the PC that the demo invents
		for i := range int64(parts) {
			p(total*i/parts, total, speed)
			if _, err := bench.wait(ctx, seconds/parts); err != nil {
				return err
			}
		}
		p(total, total, speed)
		return nil
	}
	var installed []string // one call at a time
	return trial.Deps{
		EngineName: "llama.cpp (demo)",
		ListDate:   "demo",
		Variants:   func(hardware.Machine) []string { return []string{"cuda13", "vulkan", "cpu"} },
		Install: func(ctx context.Context, variant string, p trial.Progress) error {
			if slices.Contains(installed, variant) { // a trial that resumes finds it in place
				return nil
			}
			err := fetch(ctx, 620<<20, 150, p)
			if err == nil {
				installed = append(installed, variant)
			}
			return err
		},
		Prove: func(ctx context.Context, _ string) error { _, err := bench.wait(ctx, 60); return err },
		Download: func(ctx context.Context, o models.Offer, p trial.Progress) ([]string, bool, error) {
			var paths []string
			for _, f := range o.Files {
				paths = append(paths, "demo/"+f.Path)
			}
			return paths, true, fetch(ctx, o.DownloadBytes(), 100+float64(o.DownloadBytes())/gib*20, p)
		},
		Facts:   func(models.Offer, []string) trial.FileFacts { return trial.FileFacts{Blocks: 48} },
		Bench:   bench,
		Bank:    Bank,
		Machine: func(context.Context) hardware.Machine { return Machine() },
		Sample: func(context.Context) hardware.Machine {
			m := Machine()
			if c := bench.current(); c != nil && c.Variant != "cpu" {
				m.Cards[0].FreeMiB -= min(bench.Profiles[c.ModelID].SizeMiB+900, 10200)
				m.Cards[0].UtilPct, m.Cards[0].TempC = 88+int(10*hash(time.Now())), 63+int(6*hash(time.Now()))
			}
			return m
		},
		Interval:  Interval,
		Paired:    Paired,
		KeepAwake: func() func() { return func() {} },
	}
}

// rates gives the share of right answers of each question.
func rates(v []scoring.Verdict) map[string]float64 {
	right, asked := map[string]float64{}, map[string]float64{}
	for _, x := range v {
		if x.State != sandbox.Unscored {
			asked[x.ID]++
			if x.State == sandbox.Passed {
				right[x.ID]++
			}
		}
	}
	out := map[string]float64{}
	for id, n := range asked {
		out[id] = right[id] / n
	}
	return out
}

func spread(values []float64) (mean, margin float64) {
	for _, v := range values {
		mean += v
	}
	n := float64(len(values))
	mean /= n
	for _, v := range values {
		margin += (v - mean) * (v - mean)
	}
	return mean, 1.96 * math.Sqrt(margin) / n
}

// Interval is close to the real statistics, without the sandbox.
func Interval(_ context.Context, answers []scoring.Verdict) (lo, hi float64, err error) {
	var values []float64
	r := rates(answers)
	for _, id := range slices.Sorted(maps.Keys(r)) {
		values = append(values, r[id])
	}
	if len(values) == 0 {
		return 0, 1, nil
	}
	mean, margin := spread(values)
	return max(0, mean-margin), min(1, mean+margin), nil
}

// Paired is close to the real statistics, without the sandbox.
func Paired(_ context.Context, a, b []scoring.Verdict) (scoring.Pair, error) {
	x, y := rates(a), rates(b)
	var values []float64
	for _, id := range slices.Sorted(maps.Keys(x)) {
		if _, both := y[id]; both {
			values = append(values, x[id]-y[id])
		}
	}
	if len(values) == 0 {
		return scoring.Pair{}, nil
	}
	mean, margin := spread(values)
	p := scoring.Pair{Delta: mean, Lo: mean - margin, Hi: mean + margin, N: len(values)}
	p.Significant = p.Lo > 0 || p.Hi < 0
	return p, nil
}
