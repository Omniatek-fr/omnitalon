package trial_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Omniatek-fr/omnitalon/internal/api"
	"github.com/Omniatek-fr/omnitalon/internal/choice"
	"github.com/Omniatek-fr/omnitalon/internal/fault"
	"github.com/Omniatek-fr/omnitalon/internal/hardware"
	"github.com/Omniatek-fr/omnitalon/internal/measure"
	"github.com/Omniatek-fr/omnitalon/internal/models"
	"github.com/Omniatek-fr/omnitalon/internal/sandbox"
	"github.com/Omniatek-fr/omnitalon/internal/scoring"
	"github.com/Omniatek-fr/omnitalon/internal/store"
	"github.com/Omniatek-fr/omnitalon/internal/trial"
	"github.com/Omniatek-fr/omnitalon/internal/trial/demo"
)

func TestMain(m *testing.M) {
	trial.SetTimes(10*time.Millisecond, 10*time.Millisecond, 200*time.Millisecond)
	os.Exit(m.Run())
}

// world is a PC with its models, its bench and its database.
type world struct {
	*testing.T
	dir   string
	deps  trial.Deps
	bench *demo.Bench
	need  api.Need
	offer []models.Offer
	ctx   int
	store *store.Store

	mu      sync.Mutex
	played  []string // steps that the bench ended
	starts  []string // configurations
	notices []string
}

func offer(id string, sizeMiB int) models.Offer {
	return models.Offer{ID: id, Name: strings.ToUpper(id), CtxTrain: 32768, Thinking: "none", Files: []models.File{{Path: id + ".gguf", Size: int64(sizeMiB) << 20, SHA256: "x"}}}
}

const asked = 20

// newWorld has two dense models on one card, A better and slower than B, and a bank of 20 questions with 10 in the triage.
func newWorld(t *testing.T) *world {
	w := &world{T: t, dir: t.TempDir(), deps: demo.Deps(0), ctx: 8192, offer: []models.Offer{offer("a", 6000), offer("b", 3000)},
		need: api.Need{Need: "chat", Length: "messages", Priority: "balanced", Formula: "full", TestLang: "fr"}}
	w.bench = w.deps.Bench.(*demo.Bench)
	w.bench.Profiles = map[string]demo.Profile{"a": {Read: 1000, Write: 40, Right: 0.95}, "b": {Read: 2000, Write: 80, Right: 0.6}}
	w.bench.OnPlay = func(_ context.Context, c measure.Config, st measure.Step) error { w.log(c, st); return nil }
	w.bench.OnLoad = func(_ context.Context, c measure.Config) error { w.logStart(c); return nil }
	w.deps.Bank = func(need, lang string) trial.Bank {
		b := demo.Bank(need, lang)
		b.All = b.All[:asked]
		b.Triage = slices.Clone(b.All[:10])
		return b
	}
	return w
}

func (w *world) log(c measure.Config, st measure.Step) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.played = append(w.played, fmt.Sprintf("%s %s %d %v %v | %s %s %s %d", c.ModelID, c.Variant, c.Ctx, c.Think, c.Settings, st.Stage, st.Kind, st.Item, st.Pass))
}

func (w *world) logStart(c measure.Config) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.starts = append(w.starts, fmt.Sprintf("%s %s %d %v %v", c.ModelID, c.Variant, c.Ctx, c.Think, strings.Join(c.Settings, "+")))
}

func (w *world) count(part string) (n int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, p := range w.played {
		if strings.Contains(p, part) {
			n++
		}
	}
	return n
}

// open is a start of the program.
func (w *world) open() *trial.Runner {
	w.Helper()
	if w.store != nil {
		w.store.Close()
	}
	s, err := store.Open(filepath.Join(w.dir, "o.db"))
	if err != nil {
		w.Fatal(err)
	}
	w.store = s
	w.Cleanup(func() { s.Close() })
	r, err := trial.New(s, w.deps)
	if err != nil {
		w.Fatal(err)
	}
	return r
}

func (w *world) plan() api.Plan {
	p := api.Plan{Need: w.need, Ctx: w.ctx}
	for _, o := range w.offer {
		p.Models = append(p.Models, api.Planned{Offer: o})
	}
	return p
}

// follow waits for the end of the trial, or its pause.
func (w *world) follow(r *trial.Runner) api.Run {
	w.Helper()
	events, leave := r.Subscribe()
	defer leave()
	limit := time.After(time.Minute)
	for {
		select {
		case e := <-events:
			switch data := e.Data.(type) {
			case fault.Fault:
				w.notices = append(w.notices, data.Code)
			case api.Run:
				if data.State != "running" && data.State != "stopping" && data.State != "none" {
					return data
				}
			}
		case <-limit:
			w.Fatalf("still at %+v", r.Run())
		}
	}
}

func (w *world) start() (*trial.Runner, api.Run) {
	w.Helper()
	r := w.open()
	if err := r.Start(w.need, w.plan()); err != nil {
		w.Fatal(err)
	}
	return r, w.follow(r)
}

// answer plays a trial to its end.
func (w *world) answer() api.Answer {
	w.Helper()
	r, run := w.start()
	return w.conclusion(r, run)
}

func (w *world) conclusion(r *trial.Runner, run api.Run) api.Answer {
	w.Helper()
	if run.State != "done" || run.LeftS != 0 {
		w.Fatalf("%+v %+v", run, run.Fault)
	}
	a, err := r.Answer(0)
	if err != nil {
		w.Fatal(err)
	}
	seen := map[string]bool{}
	for _, p := range w.played {
		if seen[p] {
			w.Errorf("played twice: %s", p)
		}
		seen[p] = true
	}
	return a
}

func notes(a api.Answer) string {
	var codes []string
	for _, n := range a.Notes {
		codes = append(codes, n.Code)
	}
	return strings.Join(codes, " ")
}

func outs(a api.Answer) string {
	var list []string
	for _, r := range a.Others {
		if r.Out != nil {
			list = append(list, r.Model+":"+r.Out.Code)
		}
	}
	return strings.Join(list, " ")
}

func code(f *fault.Fault) string {
	if f == nil {
		return ""
	}
	return f.Code
}

func TestFullTrial(t *testing.T) {
	w := newWorld(t)
	w.bench.Profiles["a"] = demo.Profile{Read: 1000, Write: 40, Right: 0.95, Gains: map[string]demo.Gain{"spec/ngram": {Read: 1, Write: 1.2}}}
	r := w.open()
	if err := r.Start(w.need, w.plan()); err != nil {
		t.Fatal(err)
	}
	if err := r.Start(w.need, w.plan()); fault.Of(err).Code != "trial.open" {
		t.Errorf("a second trial: %v", err)
	}
	a := w.conclusion(r, w.follow(r))
	if a.Winner.Model != "a" || !slices.Equal(a.Winner.Settings, []string{"spec/ngram"}) || a.GainPct < 15 || a.GainPct > 20 || a.Below || a.AllSlow || !a.Tuned || a.Threshold != 0.85 {
		t.Errorf("%+v", a)
	}
	if a.Winner.Score < 0.85 || a.Winner.Asked != asked || a.Winner.Lo <= 0 || a.Winner.Lo > a.Winner.Score || a.Winner.Hi < a.Winner.Score || a.Winner.TimeS <= 0 || a.Winner.Where != "card" {
		t.Errorf("%+v", a.Winner)
	}
	if a.Faster == nil || a.Faster.Model != "b" || a.Fairer != nil || len(a.Others) != 1 || len(a.Losers) != 1 || a.Losers[0].ID != "b" || notes(a) != "" {
		t.Errorf("%+v %+v", a.Faster, a)
	}
	// The first steps of a model, in their order; the triage counts in the first pass; both finalists have three passes.
	var first []string
	for _, p := range w.played[:8] {
		first = append(first, strings.TrimSpace(strings.SplitN(p, "| ", 2)[1]))
	}
	want := []string{"triage check  1", "triage warmup  1", "triage write  1", "triage write  2", "triage write  3", "triage read 4000 1", "triage read 500 1"}
	if !slices.Equal(first[:7], want) || !strings.HasPrefix(first[7], "triage question") {
		t.Errorf("%q", first)
	}
	if n := w.count("question"); n != 2*3*asked {
		t.Errorf("%d questions", n)
	}
	// a, b, then the passes begin with the model that is loaded: b a, a b, b a. Then the tuning.
	if got := len(w.starts); got != 2+3+3 {
		t.Errorf("%d starts: %q", got, w.starts)
	}

	d, err := r.Details(0)
	if err != nil || len(d.Models) != 2 || len(d.Tuning) != 3 || !d.Tuning[2].Kept || d.Tuning[2].GainPct != a.GainPct || len(d.Families["a"]) != 4 || len(d.Command) == 0 {
		t.Errorf("%+v %v", d, err)
	}
	if c, err := r.Final(0); err != nil || !slices.Equal(c.Settings, a.Winner.Settings) || !slices.Equal(c.Args, []string{"--spec-type", "ngram-mod"}) || len(c.Files) != 1 {
		t.Errorf("%+v %v", c, err)
	}
	if list, err := r.Trials(); err != nil || len(list) != 1 || list[0].Winner != "A" || list[0].State != "done" {
		t.Errorf("%+v %v", list, err)
	}
	if err := r.Start(w.need, w.plan()); err != nil {
		t.Errorf("a new trial after the first: %v", err)
	}
	if err := r.Abandon(); err != nil || r.Run().State != "none" {
		t.Errorf("%v %+v", err, r.Run())
	}
}

func TestOutcomes(t *testing.T) {
	tie := func(context.Context, []scoring.Verdict, []scoring.Verdict) (scoring.Pair, error) {
		return scoring.Pair{Delta: 0.02, Lo: -0.05, Hi: 0.09, N: asked}, nil
	}
	for _, c := range []struct {
		name  string
		set   func(*world)
		check func(*world, api.Answer) bool
	}{
		{"tie: same time, smaller file", func(w *world) {
			w.bench.Profiles["b"] = demo.Profile{Read: 1000, Write: 40.5, Right: 0.95}
			w.deps.Paired = tie
		}, func(w *world, a api.Answer) bool {
			return a.Winner.Model == "b" && slices.Equal(a.Tied, []string{"A"}) && a.Faster == nil
		}},
		{"nobody reaches the threshold", func(w *world) {
			w.bench.Profiles["a"] = demo.Profile{Read: 1000, Write: 40, Right: 0.8}
		}, func(w *world, a api.Answer) bool { return a.Below && a.Winner.Model == "a" }},
		{"all slow", func(w *world) {
			w.bench.Profiles["a"] = demo.Profile{Read: 100, Write: 4, Right: 0.95}
			w.bench.Profiles["b"] = demo.Profile{Read: 100, Write: 6, Right: 0.6}
		}, func(w *world, a api.Answer) bool { return a.AllSlow && a.Winner.Model == "a" && outs(a) == "" }},
		{"one is slow, and is not asked anything", func(w *world) {
			w.bench.Profiles["a"] = demo.Profile{Read: 1000, Write: 7.5, Right: 0.95}
		}, func(w *world, a api.Answer) bool {
			return !a.AllSlow && a.Winner.Model == "b" && outs(a) == "a:model.slow" && w.count("a cuda13 8192 false [] | triage question") == 0
		}},
		{"one is too long for Full, and is asked no more than four questions", func(w *world) {
			w.bench.Profiles["a"] = demo.Profile{Read: 1000, Write: 9, Right: 0.95, Thinks: 3000}
			w.offer[0].Thinking = "always"
		}, func(w *world, a api.Answer) bool {
			return a.Winner.Model == "b" && outs(a) == "a:model.long" && w.count("a cuda13 8192 true [] | triage question") == 4 && w.count("a cuda13 8192 true [] | quality question") == 0
		}},
		{"all too long: the best one goes on alone", func(w *world) {
			for i, id := range []string{"a", "b"} {
				w.bench.Profiles[id] = demo.Profile{Read: 1000, Write: 9, Right: 0.95 - 0.35*float64(i), Thinks: 3000}
				w.offer[i].Thinking = "always"
			}
		}, func(w *world, a api.Answer) bool {
			return a.Winner.Model == "a" && a.Winner.Asked >= asked && outs(a) == "b:model.long" && w.count("b cuda13 8192 true [] | quality question") == 0
		}},
		{"the thoughts of the winner are too long for Full: they are stopped, and it is said", func(w *world) {
			w.need.Need = "reason"
			w.offer = w.offer[:1]
			w.offer[0].Thinking = "switchable"
			w.bench.Profiles["a"] = demo.Profile{Read: 1000, Write: 20, Right: 0.9, Thinks: 6000}
		}, func(w *world, a api.Answer) bool {
			return !a.Winner.Think && notes(a) == "think.long" && w.count("true [] | quality question") == 4 && w.count("false [] | quality question") >= asked-10
		}},
		{"most answers are wrong", func(w *world) {
			w.bench.Profiles["b"] = demo.Profile{Read: 1000, Write: 40, Right: 0.1}
		}, func(w *world, a api.Answer) bool {
			return a.Winner.Model == "a" && outs(a) == "b:model.wrong" && a.Faster == nil
		}},
		{"the default settings are the best", func(w *world) {}, func(w *world, a api.Answer) bool {
			return a.Tuned && a.GainPct == 0 && len(a.Winner.Settings) == 0 && w.count("tune2") == 0
		}},
		{"one model only", func(w *world) { w.offer = w.offer[:1] }, func(w *world, a api.Answer) bool {
			return a.Winner.Model == "a" && len(a.Others) == 0 && a.Faster == nil && a.Fairer == nil && len(a.Losers) == 0
		}},
		{"express", func(w *world) { w.need.Formula = "express" }, func(w *world, a api.Answer) bool {
			return a.Winner.Model == "a" && a.Winner.Score == -1 && a.Winner.Asked == 0 && a.Tuned && w.count("quality") == 0 && a.Faster != nil && a.Faster.Score == -1
		}},
		{"nobody is right: the best of the quick and of the slow stays, and it is said", func(w *world) {
			w.need.Formula = "express"
			w.bench.Profiles["a"] = demo.Profile{Read: 1000, Write: 40, Right: -1}
			w.bench.Profiles["b"] = demo.Profile{Read: 100, Write: 5, Right: 0.3}
		}, func(w *world, a api.Answer) bool {
			return a.Winner.Model == "b" && a.AllSlow && outs(a) == "a:model.wrong" && notes(a) == "quality.poor" && a.Notes[0].Params["asked"] == 10.0 &&
				a.Notes[0].Params["right"] == float64(a.Winner.First.Right) && a.Winner.First.Right < 5 && a.Tuned
		}},
		{"the only model is wrong, all the questions", func(w *world) {
			w.offer = w.offer[:1]
			w.bench.Profiles["a"] = demo.Profile{Read: 1000, Write: 40, Right: 0.2, Gains: map[string]demo.Gain{"spec/ngram": {Read: 1, Write: 1.2}}}
		}, func(w *world, a api.Answer) bool {
			return a.Winner.Model == "a" && a.Below && a.GainPct > 10 && notes(a) == "quality.poor" && a.Notes[0].Params["asked"] == float64(asked) && w.count("question") == 3*asked
		}},
		{"a slow model that is right takes the place of a quick one that is wrong", func(w *world) {
			w.bench.Profiles["a"] = demo.Profile{Read: 100, Write: 5, Right: 0.95}
			w.bench.Profiles["b"] = demo.Profile{Read: 1000, Write: 40, Right: 0.1}
		}, func(w *world, a api.Answer) bool {
			return a.Winner.Model == "a" && a.AllSlow && outs(a) == "b:model.wrong" && notes(a) == ""
		}},
		{"night", func(w *world) { w.need.Formula = "night"; w.ctx = 4096 }, func(w *world, a api.Answer) bool {
			return w.count("quality question") == 2*(3*asked-10) && notes(a) == "model.reach" && a.Notes[0].Params["ctx"] == 32768.0 && w.count("a cuda13 32768") == 1
		}},
		{"a third model takes the place of a finalist that kills its engine", func(w *world) {
			w.offer = append(w.offer, offer("c", 3000))
			w.bench.Profiles["c"] = demo.Profile{Read: 900, Write: 30, Right: 0.7}
			play := w.bench.OnPlay
			w.bench.OnPlay = func(ctx context.Context, c measure.Config, st measure.Step) error {
				if c.ModelID == "b" && st.Stage == measure.Quality && st.Pass == 2 {
					return errors.New("the engine is dead")
				}
				return play(ctx, c, st)
			}
		}, func(w *world, a api.Answer) bool {
			return a.Winner.Model == "a" && outs(a) == "b:engine.dies" && w.count("c cuda13 8192 false [] | quality question") == 3*asked-10
		}},
		{"hidden codes are lost by one", func(w *world) {
			w.ctx, w.need.Need = 32768, "documents"
			w.bench.Profiles["a"] = demo.Profile{Read: 1000, Write: 40, Right: 0.95, Lost: true}
		}, func(w *world, a api.Answer) bool {
			return a.Winner.Model == "b" && outs(a) == "a:model.forgets" && w.count("a cuda13 32768 false [] | quality question") == 0
		}},
		{"hidden codes are lost by both", func(w *world) {
			w.ctx, w.need.Need = 32768, "documents"
			w.bench.Profiles["a"] = demo.Profile{Read: 1000, Write: 40, Right: 0.95, Lost: true}
			w.bench.Profiles["b"] = demo.Profile{Read: 2000, Write: 80, Right: 0.6, Lost: true}
		}, func(w *world, a api.Answer) bool { return a.Winner.Model == "a" && notes(a) == "model.forgets" }},
		{"the statistics fail: the scores decide, and it is said", func(w *world) {
			w.need.Priority = "quality"
			w.deps.Paired = func(context.Context, []scoring.Verdict, []scoring.Verdict) (scoring.Pair, error) {
				return scoring.Pair{}, errors.New("no sandbox")
			}
		}, func(w *world, a api.Answer) bool {
			return a.Winner.Model == "a" && len(a.Tied) == 0 && notes(a) == "sandbox.off"
		}},
		{"gibberish on the cards, then the processor", func(w *world) {
			w.bench.Profiles["a"] = demo.Profile{Read: 9000, Write: 90, Right: 0.95, Garbles: []string{"cuda13", "vulkan"}}
		}, func(w *world, a api.Answer) bool {
			return a.Winner.Model == "a" && a.Winner.Variant == "cpu" && a.Winner.Where == "ram" && notes(a) == "engine.changed" &&
				slices.Contains(w.notices, "engine.changed") && w.count("a cuda13") == 1 && w.count("a vulkan") == 1
		}},
		{"gibberish everywhere", func(w *world) {
			w.bench.Profiles["a"] = demo.Profile{Read: 9000, Write: 90, Right: 0.95, Garbles: []string{"cuda13", "vulkan", "cpu"}}
		}, func(w *world, a api.Answer) bool { return a.Winner.Model == "b" && outs(a) == "a:engine.gibberish" }},
		{"a dense model starts again with a smaller cache", func(w *world) {
			w.bench.OnLoad = func(_ context.Context, c measure.Config) error {
				w.logStart(c)
				if c.ModelID == "b" || !slices.Contains(c.Settings, choice.CacheQ8) {
					return fault.New("model.memory", nil)
				}
				return nil
			}
		}, func(w *world, a api.Answer) bool {
			return a.Winner.Model == "a" && slices.Equal(a.Winner.Settings, []string{choice.CacheQ8}) && outs(a) == "b:model.memory" && w.count("control") == 0
		}},
		{"a variant that does not work is skipped", func(w *world) {
			w.deps.Prove = func(_ context.Context, variant string) error {
				if variant == "cuda13" {
					return fault.New("engine.offcard", nil)
				}
				return nil
			}
		}, func(w *world, a api.Answer) bool {
			return a.Winner.Variant == "vulkan" && slices.Contains(w.notices, "engine.offcard")
		}},
		{"a model cannot be downloaded, another reads too little", func(w *world) {
			w.offer = append(w.offer, offer("c", 3000))
			w.offer[2].CtxTrain = 4096
			download := w.deps.Download
			w.deps.Download = func(ctx context.Context, o models.Offer, p trial.Progress) ([]string, bool, error) {
				if o.ID == "a" {
					return nil, false, fault.New("model.download", nil)
				}
				return download(ctx, o, p)
			}
		}, func(w *world, a api.Answer) bool {
			return a.Winner.Model == "b" && outs(a) == "a:model.download c:model.ctx"
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := newWorld(t)
			c.set(w)
			if a := w.answer(); !c.check(w, a) {
				t.Errorf("%+v\nothers %+v\nnotes %+v\nstarts %q\nnotices %q", a, a.Others, a.Notes, w.starts, w.notices)
			}
		})
	}
}

// Express tries the first model, and a spare only when those before it do not suit.
func TestSpares(t *testing.T) {
	for _, c := range []struct {
		name          string
		a, b, c       float64 // right answers
		set           func(*world)
		tried, winner string
		outs, notes   string
	}{
		{"the first one suits", 0.95, 0.95, 0.95, nil, "a", "a", "", ""},
		{"under two thirds, and the next one is better", 0.55, 0.95, 0.95, nil, "ab", "b", "", ""},
		{"under two thirds, and the next ones are worse", 0.55, 0.2, 0.2, nil, "abc", "a", "b:model.wrong c:model.wrong", ""},
		{"nobody is right", 0.1, 0.35, 0.1, nil, "abc", "b", "a:model.wrong c:model.wrong", "quality.poor"},
		{"the first one is slow", 0.95, 0.95, 0.95, func(w *world) { w.bench.Profiles["a"] = demo.Profile{Read: 100, Write: 5, Right: 0.95} }, "ab", "b", "a:model.slow", ""},
		{"the first one does not start", 0.95, 0.95, 0.95, func(w *world) {
			w.bench.OnLoad = func(_ context.Context, c measure.Config) error {
				if c.ModelID == "a" {
					return fault.New("engine.start", nil)
				}
				return nil
			}
		}, "b", "b", "a:engine.start", ""},
		{"a spare cannot be downloaded: the trial has its answer all the same", 0.55, 0.95, 0.55, func(w *world) {
			download := w.deps.Download
			w.deps.Download = func(ctx context.Context, o models.Offer, p trial.Progress) ([]string, bool, error) {
				if o.ID == "b" {
					return nil, false, fault.New("disk.room", nil)
				}
				return download(ctx, o, p)
			}
		}, "ac", "a", "b:disk.room", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := newWorld(t)
			w.need.Formula = "express"
			w.offer = append(w.offer, offer("c", 3000))
			for i, right := range []float64{c.a, c.b, c.c} {
				w.bench.Profiles[w.offer[i].ID] = demo.Profile{Read: 1000, Write: 40, Right: right}
			}
			if c.set != nil {
				c.set(w)
			}
			plan := w.plan()
			plan.Models[1].Spare, plan.Models[2].Spare = true, true
			plan.Models[0], plan.Models[1] = plan.Models[1], plan.Models[0] // whatever the order, those to try come first
			r := w.open()
			if err := r.Start(w.need, plan); err != nil {
				t.Fatal(err)
			}
			a := w.conclusion(r, w.follow(r))
			tried := ""
			for _, id := range []string{"a", "b", "c"} {
				if w.count(id+" cuda13") > 0 {
					tried += id
				}
			}
			if tried != c.tried || a.Winner.Model != c.winner || outs(a) != c.outs || notes(a) != c.notes || a.Winner.First == nil || a.Winner.First.Asked != 10 || a.Winner.Score != -1 {
				t.Errorf("tried %s, %+v %+v, out %s, notes %s", tried, a.Winner, a.Winner.First, outs(a), notes(a))
			}
			if d, err := r.Details(0); err != nil || len(d.Models) != len(a.Others)+1 {
				t.Errorf("%+v %v", d.Models, err)
			}
		})
	}
}

func TestThoughts(t *testing.T) {
	for _, c := range []struct {
		right float64
		think bool
	}{{0.7, true}, {0.93, false}} { // 0.7 is below the threshold, and the thoughts add 0.05: enough to be measured as better here
		w := newWorld(t)
		w.need.Need, w.need.Priority, w.offer = "reason", "quality", w.offer[:1]
		w.offer[0].Thinking = "switchable"
		w.bench.Profiles["a"] = demo.Profile{Read: 1000, Write: 40, Right: c.right, Thinks: 1000}
		w.deps.Paired = func(_ context.Context, a, b []scoring.Verdict) (scoring.Pair, error) {
			return scoring.Pair{Delta: 0.05, Lo: 0.01, Hi: 0.1, N: asked, Significant: c.think}, nil
		}
		a := w.answer()
		if a.Winner.Think != c.think || w.count("a cuda13 8192 true [] | quality question") != 3*asked {
			t.Errorf("%v: %+v", c, a.Winner)
		}
		// 500 read at 1000/s, then 1500 and perhaps 1000 thoughts written at 40/s.
		want := 38.0
		if c.think {
			want = 63
		}
		if a.Winner.TimeS < want-1 || a.Winner.TimeS > want+1 {
			t.Errorf("%v: %v s", c, a.Winner.TimeS)
		}
	}
}

// In the real bank the families follow each other, the short answers first: the long ones must be seen in time.
func TestLongThoughtsAreSeenWhateverTheOrder(t *testing.T) {
	w := newWorld(t)
	w.need.Need, w.offer = "reason", w.offer[:1]
	w.offer[0].Thinking = "switchable"
	w.bench.Profiles["a"] = demo.Profile{Read: 1000, Write: 20, Right: 0.9, Thinks: 100}
	b := trial.Bank{Version: "1", Print: "1", Families: map[string]string{}}
	for i := range 60 {
		id := fmt.Sprintf("knowledge.%02d", i)
		if i >= 24 {
			id = fmt.Sprintf("reasoning.%02d", i)
		}
		b.All = append(b.All, id)
		b.Families[id], _, _ = strings.Cut(id, ".")
	}
	b.Triage = append(slices.Clone(b.All[30:37]), b.All[:5]...)
	w.deps.Bank = func(string, string) trial.Bank { return b }
	w.deps.Bench = edited{w.bench, func(st measure.Step, r *measure.Reading) {
		if st.Stage == measure.Quality && r.ThinkTokens > 0 && strings.HasPrefix(st.Item, "reasoning") {
			r.WallS = 200
		}
	}}
	if a := w.answer(); a.Winner.Think || notes(a) != "think.long" || w.count("true [] | quality question") > 12 {
		t.Errorf("think %v, notes %s, %d questions with thoughts", a.Winner.Think, notes(a), w.count("true [] | quality question"))
	}
}

// An engine that dies while the winner thinks says nothing of the model: the answer stays, and tells that the thoughts were not
// compared.
func TestThoughtsThatKillTheEngine(t *testing.T) {
	w := newWorld(t)
	w.need.Need, w.offer = "reason", w.offer[:1]
	w.offer[0].Thinking = "switchable"
	w.bench.OnPlay = func(_ context.Context, c measure.Config, _ measure.Step) error {
		if c.Think {
			return errors.New("the engine died")
		}
		return nil
	}
	a := w.answer()
	if a.Winner.Think || !slices.ContainsFunc(a.Notes, func(f fault.Fault) bool { return f.Code == "think.off" && f.Params["model"] == "A" }) {
		t.Errorf("%+v, notes %+v", a.Winner, a.Notes)
	}
}

// A model with experts bigger than the card gains from a compressed cache, which must not harm its answers.
func TestControl(t *testing.T) {
	for _, c := range []struct {
		name  string
		harm  float64
		fails bool
		want  []string
	}{
		{"accepted", 0, false, []string{choice.CacheQ8, "threads/8"}},
		{"refused", -0.5, false, []string{"threads/8"}},
		{"not proven", 0, true, []string{"threads/8"}},
	} {
		w := newWorld(t)
		w.offer = []models.Offer{offer("a", 20000)}
		w.offer[0].Experts = true
		w.bench.Profiles["a"] = demo.Profile{SizeMiB: 20000, Read: 1000, Write: 40, Right: 0.95, Gains: map[string]demo.Gain{choice.CacheQ8: {Read: 1, Write: 1.2, Right: c.harm}, "threads/8": {Read: 1, Write: 1.1}}}
		if c.fails {
			w.deps.Paired = func(context.Context, []scoring.Verdict, []scoring.Verdict) (scoring.Pair, error) {
				return scoring.Pair{}, errors.New("no sandbox")
			}
		}
		a := w.answer()
		refused := strings.Contains(notes(a), "tune.refused")
		if !slices.Equal(a.Winner.Settings, c.want) || refused != (c.name != "accepted") || w.count("control question") != asked || a.Winner.Where != "spill" || a.Winner.Score < 0.85 {
			t.Errorf("%s: %+v %s", c.name, a.Winner, notes(a))
		}
	}
}

func TestNobodyIsLeft(t *testing.T) {
	w := newWorld(t)
	w.bench.OnLoad = func(context.Context, measure.Config) error { return fault.New("engine.start", nil) }
	r, run := w.start()
	if run.State != "failed" || code(run.Fault) != "trial.nobody" || len(run.Ranking) != 2 || code(run.Ranking[0].Out) != "engine.start" {
		t.Errorf("%+v %v", run, run.Fault)
	}
	if _, err := r.Answer(0); fault.Of(err).Code != "trial.none" {
		t.Errorf("%v", err)
	}
	if err := r.Resume(); fault.Of(err).Code != "trial.none" {
		t.Errorf("a failed trial resumes: %v", err)
	}

	w = newWorld(t)
	w.deps.Prove = func(context.Context, string) error { return fault.New("engine.glibc", nil) }
	if _, run := w.start(); run.State != "failed" || code(run.Fault) != "engine.glibc" {
		t.Errorf("%+v %v", run, run.Fault)
	}
}

func TestRefusedStarts(t *testing.T) {
	w := newWorld(t)
	r := w.open()
	need := w.need
	need.Need = ""
	empty, blocked := w.plan(), w.plan()
	for i := range empty.Models {
		empty.Models[i].Removed = true
	}
	blocked.Problems = []fault.Fault{{Code: "disk.room"}}
	for want, err := range map[string]error{"need.missing": r.Start(need, w.plan()), "plan.empty": r.Start(w.need, empty), "disk.room": r.Start(w.need, blocked)} {
		if fault.Of(err).Code != want {
			t.Errorf("%v, want %s", err, want)
		}
	}
	if r.Stop(); r.Run().State != "none" {
		t.Errorf("%+v", r.Run())
	}
}

// The time of the tests ends the passes, but never in the middle of one.
func TestBudget(t *testing.T) {
	w := newWorld(t)
	var mu sync.Mutex
	now := time.Duration(0)
	w.deps.Clock = func() (time.Time, time.Duration) {
		mu.Lock()
		defer mu.Unlock()
		return time.Unix(0, 0).Add(now), now
	}
	play := w.bench.OnPlay
	w.bench.OnPlay = func(ctx context.Context, c measure.Config, st measure.Step) error {
		mu.Lock()
		now += 29 * time.Second // 34 steps in the triage, 60 in the first pass, 80 in the second: 3 600 s are over in the second
		mu.Unlock()
		return play(ctx, c, st)
	}
	w.deps.Bank = func(need, lang string) trial.Bank {
		b := demo.Bank(need, lang)
		b.All = b.All[:40]
		b.Triage = slices.Clone(b.All[:10])
		return b
	}
	a := w.answer()
	if n := w.count("question"); n != 2*2*40 || notes(a) != "trial.budget" || a.Winner.Asked != 40 {
		t.Errorf("%d questions, %+v", n, a)
	}
}

// The program is killed, or the user stops, at each step in turn: what was written is not played again, what was interrupted
// is, and the answer is the same.
func TestInterruptionAnywhere(t *testing.T) {
	small := func(t *testing.T) *world {
		w := newWorld(t)
		w.offer = []models.Offer{offer("a", 20000), offer("b", 3000)}
		w.offer[0].Experts = true
		w.bench.Profiles["a"] = demo.Profile{SizeMiB: 20000, Read: 1000, Write: 40, Right: 0.95, Gains: map[string]demo.Gain{choice.CacheQ8: {Read: 1, Write: 1.2}, "threads/8": {Read: 1, Write: 1.1}}}
		w.bench.Profiles["b"] = demo.Profile{Read: 2000, Write: 80, Right: -1}
		w.deps.Bank = func(need, lang string) trial.Bank {
			b := demo.Bank(need, lang)
			b.All, b.Triage = b.All[:3], b.All[:1]
			return b
		}
		return w
	}
	reference := small(t)
	want := reference.answer()
	steps := slices.Clone(reference.played)
	if !strings.Contains(strings.Join(steps, "\n"), "control question") {
		t.Fatal("the reference has no control")
	}

	for i := range 2 * len(steps) {
		at, kill := i/2, i%2 == 0
		if !kill && at%5 != 0 {
			continue
		}
		t.Run(fmt.Sprintf("%d %v", at, kill), func(t *testing.T) {
			t.Parallel()
			w := small(t)
			reached, over := make(chan struct{}), make(chan struct{})
			w.bench.OnPlay = func(ctx context.Context, c measure.Config, st measure.Step) error {
				if len(w.played) == at {
					close(reached)
					if kill {
						<-over // this process is dead for the rest of the test
					}
					<-ctx.Done()
					return ctx.Err()
				}
				w.log(c, st)
				return nil
			}
			r := w.open()
			if err := r.Start(w.need, w.plan()); err != nil {
				t.Fatal(err)
			}
			<-reached
			dead := w.store
			if kill { // the files as the disk holds them
				dir := t.TempDir()
				for _, name := range []string{"o.db", "o.db-wal"} {
					data, err := os.ReadFile(filepath.Join(w.dir, name))
					if err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(filepath.Join(dir, name), data, 0o600); err != nil {
						t.Fatal(err)
					}
				}
				w.dir, w.store = dir, nil
			} else {
				r.Stop()
				if run := r.Run(); run.State != "paused" || run.Fault != nil {
					t.Fatalf("step %d: %+v", at, run)
				}
			}
			next := &demo.Bench{Profiles: w.bench.Profiles, OnLoad: w.bench.OnLoad} // a new process has a new bench
			next.OnPlay = func(_ context.Context, c measure.Config, st measure.Step) error { w.log(c, st); return nil }
			w.deps.Bench = next
			r2 := w.open()
			if run := r2.Run(); run.State != "paused" {
				t.Fatalf("step %d: %+v after a new start", at, run)
			}
			if err := r2.Resume(); err != nil {
				t.Fatal(err)
			}
			got := w.conclusion(r2, w.follow(r2))
			if !slices.Equal(slices.Sorted(slices.Values(w.played)), slices.Sorted(slices.Values(steps))) {
				t.Errorf("step %d, killed %v: %d steps, want %d", at, kill, len(w.played), len(steps))
			}
			if got.Winner.Model != want.Winner.Model || !slices.Equal(got.Winner.Settings, want.Winner.Settings) || got.GainPct != want.GainPct || got.Winner.Score != want.Winner.Score {
				t.Errorf("step %d, killed %v: %+v, want %+v", at, kill, got.Winner, want.Winner)
			}
			if kill {
				close(over)
				r.Stop()
				dead.Close()
			}
		})
	}
}

// A start that freezes the PC is not tried forever, and a stop asked by the user is not a dead start.
func TestTwoDeadStarts(t *testing.T) {
	w := newWorld(t)
	deaths := 0
	w.bench.OnPlay = func(ctx context.Context, c measure.Config, st measure.Step) error {
		if c.ModelID == "a" {
			deaths++
			return errors.New("the engine is dead")
		}
		w.log(c, st)
		return nil
	}
	if a := w.answer(); deaths != 2 || a.Winner.Model != "b" || outs(a) != "a:engine.dies" {
		t.Errorf("%d deaths, %+v", deaths, a)
	}

	w = newWorld(t)
	loading := make(chan struct{}, 1)
	stuck := true
	w.bench.OnLoad = func(ctx context.Context, c measure.Config) error {
		if stuck {
			loading <- struct{}{}
			<-ctx.Done()
			return ctx.Err()
		}
		return nil
	}
	r := w.open()
	if err := r.Start(w.need, w.plan()); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		<-loading
		r.Stop()
		if err := r.Resume(); err != nil {
			t.Fatal(err)
		}
	}
	<-loading
	r.Stop()
	stuck = false
	if err := r.Resume(); err != nil {
		t.Fatal(err)
	}
	if a := w.conclusion(r, w.follow(r)); a.Winner.Model != "a" {
		t.Errorf("%+v", a)
	}
}

func TestProblemsOfThePCPause(t *testing.T) {
	w := newWorld(t)
	offline := true
	download := w.deps.Download
	w.deps.Download = func(ctx context.Context, o models.Offer, p trial.Progress) ([]string, bool, error) {
		if offline && o.ID == "b" {
			return nil, false, fault.New("net.offline", nil)
		}
		return download(ctx, o, p)
	}
	loads := 0
	w.bench.OnLoad = func(context.Context, measure.Config) error {
		if loads++; loads <= 2 {
			return errors.New("no port is free")
		}
		return nil
	}
	r, run := w.start()
	if run.State != "paused" || code(run.Fault) != "net.offline" {
		t.Fatalf("%+v %v", run, run.Fault)
	}
	offline = false
	r = w.open() // the reason is still there after a new start of the program
	if run := r.Run(); run.State != "paused" || code(run.Fault) != "net.offline" {
		t.Fatalf("%+v %v", run, run.Fault)
	}
	if err := r.Resume(); err != nil {
		t.Fatal(err)
	}
	if run := w.follow(r); run.State != "paused" || code(run.Fault) != "internal" || loads != 2 {
		t.Fatalf("%+v %v, %d loads", run, run.Fault, loads)
	}
	if err := r.Resume(); err != nil {
		t.Fatal(err)
	}
	if a := w.conclusion(r, w.follow(r)); a.Winner.Model != "a" || outs(a) != "" {
		t.Errorf("%+v", a)
	}
}

// A model that did fit does not lose its place because another program takes the card.
func TestBusyCardPauses(t *testing.T) {
	w := newWorld(t)
	busy := true
	w.bench.OnLoad = func(_ context.Context, c measure.Config) error {
		if w.logStart(c); busy && len(w.starts) > 2 {
			return fault.New("model.memory", nil)
		}
		return nil
	}
	r, run := w.start()
	if run.State != "paused" || code(run.Fault) != "card.busy" || run.Ranking[0].Out != nil {
		t.Fatalf("%+v %v", run, run.Fault)
	}
	busy = false
	if err := r.Resume(); err != nil {
		t.Fatal(err)
	}
	if a := w.conclusion(r, w.follow(r)); a.Winner.Model != "a" || outs(a) != "" {
		t.Errorf("%+v", a)
	}
}

// The demo shows what the interface must show: a tuned winner with experts, the two other choices, live values.
func TestDemo(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "o.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	r, err := trial.New(s, demo.Deps(0.0002))
	if err != nil {
		t.Fatal(err)
	}
	events, leave := r.Subscribe()
	defer leave()
	need := api.Need{Need: "documents", Length: "pages", Priority: "balanced", Formula: "full", TestLang: "fr"}
	if err := r.Start(need, demo.Plan(need)); err != nil {
		t.Fatal(err)
	}
	live, downloads := map[string]bool{}, 0
	for e := range events {
		if l, ok := e.Data.(api.Live); ok {
			live[l.Phase] = true
			if l.Download != nil {
				downloads++
			}
		}
		if run, ok := e.Data.(api.Run); ok && (run.State == "done" || run.State == "paused" || run.State == "failed") {
			break
		}
	}
	a, err := r.Answer(0)
	if err != nil {
		t.Fatalf("%v %+v", err, r.Run())
	}
	if a.GainPct <= 3 || len(a.Winner.Settings) == 0 || a.Faster == nil || a.Winner.Lo <= 0 || !live["write"] || downloads == 0 {
		t.Errorf("%+v, live %v, %d downloads", a, live, downloads)
	}
}

func TestSleepDiscardsTheStep(t *testing.T) {
	w := newWorld(t)
	var mu sync.Mutex
	var slept time.Duration
	begin := time.Now()
	w.deps.Clock = func() (time.Time, time.Duration) {
		mu.Lock()
		defer mu.Unlock()
		return time.Now().Round(0).Add(slept), time.Since(begin)
	}
	tries := 0
	play := w.bench.OnPlay
	w.bench.OnPlay = func(ctx context.Context, c measure.Config, st measure.Step) error {
		if c.ModelID == "b" && st.Kind == measure.Write && st.Pass == 2 {
			if tries++; tries <= 2 { // once more than the dead starts would allow
				mu.Lock()
				slept += 31 * time.Second
				mu.Unlock()
				if tries == 1 {
					<-ctx.Done() // the beat sees it
				}
				return nil // or the end of the step does
			}
		}
		return play(ctx, c, st)
	}
	a := w.answer()
	if tries != 3 || a.Winner.Model != "a" || outs(a) != "" || !slices.Contains(w.notices, "trial.slept") {
		t.Errorf("%d tries, %q, %+v", tries, w.notices, a)
	}
}

func TestStopIsQuick(t *testing.T) {
	defer trial.SetTimes(2*time.Second, time.Second, time.Second)()
	w := newWorld(t)
	stuck, free := make(chan struct{}), make(chan struct{})
	w.bench.OnPlay = func(_ context.Context, c measure.Config, st measure.Step) error {
		if len(w.played) == 5 {
			select {
			case <-free:
			default:
				close(stuck)
				<-free // deaf to its context
			}
		}
		w.log(c, st)
		return nil
	}
	r := w.open()
	if err := r.Start(w.need, w.plan()); err != nil {
		t.Fatal(err)
	}
	<-stuck
	begin := time.Now()
	r.Stop()
	if took := time.Since(begin); took > 2*time.Second || r.Run().State != "paused" {
		t.Errorf("%v, %+v", took, r.Run())
	}
	time.AfterFunc(100*time.Millisecond, func() { close(free) })
	if err := r.Resume(); err != nil { // waits for the call that was abandoned
		t.Fatal(err)
	}
	w.follow(r)
	if a, err := r.Answer(0); err != nil || a.Winner.Model != "a" {
		t.Errorf("%+v %v", a, err)
	}
}

func TestLeft(t *testing.T) {
	w := newWorld(t)
	r := w.open()
	events, leave := r.Subscribe()
	defer leave()
	if err := r.Start(w.need, w.plan()); err != nil {
		t.Fatal(err)
	}
	var seen []api.Run
	for e := range events {
		if run, ok := e.Data.(api.Run); ok && run.State != "none" {
			seen = append(seen, run)
			if run.State == "done" {
				break
			}
		}
	}
	unknown, falling, last := false, 0, 0
	for _, run := range seen {
		if run.LeftS < 0 {
			unknown = true
			if run.Phase == "quality" || run.Phase == "tune" {
				t.Errorf("unknown in %s", run.Phase)
			}
			continue
		}
		if run.LeftS < last {
			falling++
		}
		last = run.LeftS
		if run.Done > run.Total {
			t.Errorf("%d of %d in %s", run.Done, run.Total, run.Phase)
		}
	}
	if !unknown || last != 0 || falling < len(seen)/2 {
		t.Errorf("unknown %v, last %d, %d falls in %d", unknown, last, falling, len(seen))
	}
}

// timed adds up what the starts and the steps say they took.
type timed struct {
	*demo.Bench
	spent *float64
	at    *string // the question that never ends
}

func (b timed) Load(ctx context.Context, c measure.Config) (measure.Loaded, error) {
	l, err := b.Bench.Load(ctx, c)
	*b.spent += l.LoadS
	return l, err
}

func (b timed) Play(ctx context.Context, st measure.Step) (measure.Reading, error) {
	r, err := b.Bench.Play(ctx, st)
	if *b.spent += r.WallS; b.at != nil && st.Kind == measure.Question && st.Item == *b.at {
		r.WallS, r.WriteTokens = r.WallS+400, 4096
	}
	return r, err
}

// The time that remains is close to the real one as soon as it is shown: a slow reader pays its long texts in the triage only.
func TestLeftIsClose(t *testing.T) {
	for _, p := range []demo.Profile{
		{Read: 80, Write: 20, Right: 0.95},
		{Read: 80, Write: 20, Right: 0.95, Gains: map[string]demo.Gain{"spec/ngram": {Read: 1, Write: 1.2}, "threads/16": {Read: 1.2, Write: 1}}},
		{Read: 2000, Write: 80, Right: 0.95},
	} {
		w := newWorld(t)
		w.need.Formula, w.offer = "express", w.offer[:1]
		p.SizeMiB = 6000
		w.bench.Profiles["a"] = p
		w.deps.Variants = func(hardware.Machine) []string { return []string{"vulkan"} }
		spent, endless := 0.0, ""
		w.deps.Bench = timed{w.bench, &spent, &endless}
		type look struct {
			at   float64
			left int
			run  api.Run
		}
		var looks []look
		var r *trial.Runner
		w.bench.OnPlay = func(_ context.Context, _ measure.Config, st measure.Step) error {
			run := r.Run()
			if st.Kind == measure.Question && run.Done == 9 {
				spent, endless = spent+400, st.Item // an answer that never ended: nobody could tell before, and it says nothing after
				looks = nil
				return nil
			}
			looks = append(looks, look{spent, run.LeftS, run})
			return nil
		}
		r = w.open()
		if err := r.Start(w.need, w.plan()); err != nil {
			t.Fatal(err)
		}
		w.follow(r)
		shown := 0
		for _, l := range looks {
			if l.left < 0 {
				continue
			}
			shown++
			if real := spent - l.at; float64(l.left) > 1.3*real+50 || float64(l.left) < 0.5*real-20 { // one try of the tuning takes 40 s at most
				t.Errorf("%s %d/%d: %d s announced, %.0f s left", l.run.Phase, l.run.Done, l.run.Total, l.left, real)
			}
		}
		if shown < 8 {
			t.Errorf("announced %d times", shown)
		}
	}
}

// edited is a bench whose readings the test changes.
type edited struct {
	*demo.Bench
	edit func(measure.Step, *measure.Reading)
}

func (b edited) Play(ctx context.Context, st measure.Step) (measure.Reading, error) {
	r, err := b.Bench.Play(ctx, st)
	b.edit(st, &r)
	return r, err
}

// The finalists are those of the triage, even when they think longer in the questions that follow.
func TestFinalistsAreStable(t *testing.T) {
	w := newWorld(t)
	w.offer = []models.Offer{offer("a", 6000), offer("b", 3000), offer("c", 3000)}
	for i := range w.offer {
		w.offer[i].Thinking = "always"
	}
	w.bench.Profiles = map[string]demo.Profile{"a": {Read: 1000, Write: 40, Right: 0.95, Thinks: 500}, "b": {Read: 2000, Write: 80, Right: 0.6, Thinks: 500}, "c": {Read: 2000, Write: 78, Right: 0.6, Thinks: 500}}
	w.deps.Bench = edited{w.bench, func(st measure.Step, r *measure.Reading) {
		if st.Kind == measure.Question && st.Stage == measure.Quality {
			r.ThinkTokens = 900
		}
	}}
	a := w.answer()
	// Three starts for the triage, then b a, a b, b a, and one setting.
	if n := w.count("c cuda13 8192 true [] | quality"); a.Winner.Model != "a" || n != 0 || len(w.starts) != 3+4+1 {
		t.Errorf("%d questions to the third model, %d starts: %q", n, len(w.starts), w.starts)
	}
}

// An engine that worked and does not start any more is a failure of the PC.
func TestKnownConfigurationsAreNotPutAside(t *testing.T) {
	t.Run("a finalist, once", func(t *testing.T) {
		w := newWorld(t)
		failed := false
		w.bench.OnLoad = func(_ context.Context, c measure.Config) error {
			if w.logStart(c); len(w.starts) > 2 && c.ModelID == "b" && !failed {
				failed = true
				return fault.New("engine.offcard", nil)
			}
			return nil
		}
		if a := w.answer(); !failed || outs(a) != "" || w.count("b cuda13 8192 false [] | quality question") != 3*asked-10 {
			t.Errorf("%v %+v", failed, a)
		}
	})
	t.Run("the only model, until the PC is repaired", func(t *testing.T) {
		w := newWorld(t)
		w.offer = w.offer[:1]
		broken := false
		w.bench.OnLoad = func(context.Context, measure.Config) error {
			if broken {
				return fault.New("engine.start", nil)
			}
			return nil
		}
		w.bench.OnPlay = func(_ context.Context, c measure.Config, st measure.Step) error {
			if len(w.played) == 40 && !broken {
				broken = true
				return errors.New("the driver was updated")
			}
			w.log(c, st)
			return nil
		}
		r, run := w.start()
		if run.State != "paused" || code(run.Fault) != "engine.start" || run.Ranking[0].Out != nil {
			t.Fatalf("%+v %v", run, run.Fault)
		}
		w.bench.OnLoad = nil
		if err := r.Resume(); err != nil {
			t.Fatal(err)
		}
		if a := w.conclusion(r, w.follow(r)); a.Winner.Model != "a" {
			t.Errorf("%+v", a)
		}
	})
	t.Run("the same settings in another stage", func(t *testing.T) {
		w := newWorld(t)
		w.need.Need, w.offer = "reason", w.offer[:1]
		w.offer[0].Thinking = "switchable"
		w.bench.Profiles["a"] = demo.Profile{Read: 1000, Write: 40, Right: 0.95, Thinks: 100, Gains: map[string]demo.Gain{"spec/ngram": {Read: 1, Write: 1.2}}}
		thoughts, again := 0, 0
		w.bench.OnLoad = func(_ context.Context, c measure.Config) error {
			w.logStart(c)
			if c.Think && len(c.Settings) == 0 {
				if thoughts++; thoughts == 1 {
					return fault.New("model.memory", nil)
				}
			}
			if len(c.Settings) == 0 && w.count("tune1") > 0 { // the start, measured again
				if again++; again == 1 {
					return fault.New("model.memory", nil)
				}
			}
			return nil
		}
		a := w.answer()
		if thoughts == 0 || again != 2 || w.count("a cuda13 8192 true [] | quality question") != 3*asked || a.GainPct < 10 {
			t.Errorf("%d and %d starts, %+v", thoughts, again, a)
		}
	})
}

// Express with a sandbox that does not work keeps the fastest, and says that nothing was scored.
func TestExpressSaysThatNothingIsScored(t *testing.T) {
	w := newWorld(t)
	w.need.Formula = "express"
	w.deps.Bench = edited{w.bench, func(st measure.Step, r *measure.Reading) {
		if st.Kind == measure.Question {
			r.State = sandbox.Unscored
		}
	}}
	if a := w.answer(); a.Winner.Model != "b" || notes(a) != "sandbox.off" || a.Notes[0].Params["unscored"] != 20.0 {
		t.Errorf("%+v", a)
	}
}

// A trial that starts while the loop of the one before still ends is the one that the runner shows and stops.
func TestStartWhileTheLastLoopEnds(t *testing.T) {
	w := newWorld(t)
	w.deps.KeepAwake = func() func() { return func() { time.Sleep(300 * time.Millisecond) } }
	r := w.open()
	if err := r.Start(w.need, w.plan()); err != nil {
		t.Fatal(err)
	}
	for limit := time.Now().Add(time.Minute); ; time.Sleep(time.Millisecond) {
		if _, err := r.Answer(1); err == nil {
			break
		} else if time.Now().After(limit) {
			t.Fatal(err)
		}
	}
	reached := make(chan struct{})
	w.bench.OnPlay = func(ctx context.Context, _ measure.Config, _ measure.Step) error {
		close(reached)
		<-ctx.Done()
		return ctx.Err()
	}
	if err := r.Start(w.need, w.plan()); err != nil {
		t.Fatal(err)
	}
	<-reached
	time.Sleep(500 * time.Millisecond) // the first loop is over
	if run := r.Run(); run.ID != 2 || run.State != "running" {
		t.Errorf("%+v", run)
	}
	r.Stop()
	if run := r.Run(); run.ID != 2 || run.State != "paused" {
		t.Errorf("%+v", run)
	}
}

// A subscriber that reads too late still finds the present state after the older ones.
func TestLateSubscriber(t *testing.T) {
	w := newWorld(t)
	reached := make(chan struct{})
	w.bench.OnPlay = func(ctx context.Context, c measure.Config, st measure.Step) error {
		if len(w.played) == 50 {
			close(reached)
			<-ctx.Done()
			return ctx.Err()
		}
		w.log(c, st)
		return nil
	}
	r := w.open()
	events, leave := r.Subscribe()
	if err := r.Start(w.need, w.plan()); err != nil {
		t.Fatal(err)
	}
	<-reached
	time.Sleep(200 * time.Millisecond) // about 20 live values
	leave()
	var last api.Run
	for e := range events {
		if run, ok := e.Data.(api.Run); ok {
			last = run
		}
	}
	if now := r.Run(); last.Phase != now.Phase || last.Done != now.Done {
		t.Errorf("%s %d, want %s %d", last.Phase, last.Done, now.Phase, now.Done)
	}
	r.Stop()
}

// The reading of the cards may be stuck: it says nothing about the clocks.
func TestStuckSampleIsNotASleep(t *testing.T) {
	w := newWorld(t)
	begin := time.Now()
	w.deps.Clock = func() (time.Time, time.Duration) {
		fast := 30 * time.Since(begin)
		return begin.Add(fast).Round(0), fast
	}
	w.deps.Sample = func(ctx context.Context) hardware.Machine { <-ctx.Done(); return hardware.Machine{} }
	w.bench.OnPlay = func(_ context.Context, c measure.Config, st measure.Step) error {
		if len(w.played) == 5 {
			time.Sleep(1500 * time.Millisecond) // 45 s on the clocks
		}
		w.log(c, st)
		return nil
	}
	w.need.Formula = "express"
	if w.answer(); slices.Contains(w.notices, "trial.slept") {
		t.Errorf("%q", w.notices)
	}
}

// The control and the longer texts of a night are in the time that remains before they begin.
func TestLeftCountsTheControl(t *testing.T) {
	w := newWorld(t)
	w.need.Formula, w.offer = "night", []models.Offer{offer("a", 20000)}
	w.offer[0].Experts = true
	w.bench.Profiles["a"] = demo.Profile{SizeMiB: 20000, Read: 1000, Write: 40, Right: 0.95, Gains: map[string]demo.Gain{choice.CacheQ8: {Read: 1, Write: 1.2}}}
	w.bench.OnPlay = func(context.Context, measure.Config, measure.Step) error { time.Sleep(time.Millisecond); return nil }
	r := w.open()
	events, leave := r.Subscribe()
	defer leave()
	if err := r.Start(w.need, w.plan()); err != nil {
		t.Fatal(err)
	}
	tuning, control, last := 0, 0, 0
	for e := range events {
		run, ok := e.Data.(api.Run)
		if !ok {
			continue
		}
		if run.State == "done" {
			break
		}
		switch {
		case run.Phase == "tune":
			tuning = run.LeftS
		case run.Phase == "control" && control == 0:
			control = run.LeftS
		}
		if run.Phase == "control" {
			last = run.LeftS
		}
	}
	// The control is 60 questions of about 9 s, the text of 32 768 tokens takes about 45 s with its start.
	if control < 400 || tuning < control || tuning > control+100 || last < 30 || last > 120 {
		t.Errorf("%d s left at the end of the tuning, %d in the control, %d before the last text", tuning, control, last)
	}
}
