package trial

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log"
	"slices"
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
	"github.com/Omniatek-fr/omnitalon/internal/store"
)

// Progress receives the bytes received, the total and the speed. The speed is -1 while nothing comes from the network: what a
// former run left on the disk is being checked.
type Progress func(done, total, bytesPerSec int64)

// Deps is everything a trial needs from outside. Every function ends soon after its context does.
type Deps struct {
	EngineName string // "llama.cpp b13368"
	ListDate   string // of the list of models

	Variants func(hardware.Machine) []string // of the engine, best first, "cpu" last
	Install  func(ctx context.Context, variant string, p Progress) error
	Prove    func(ctx context.Context, variant string) error
	// Download gives the files on this PC, in the order of the offer. ours: the program downloaded them, now or before.
	Download func(ctx context.Context, o models.Offer, p Progress) (paths []string, ours bool, err error)
	Facts    func(o models.Offer, paths []string) FileFacts
	Bench    measure.Bench // Close may be called while another call has not returned, and ends it
	Bank     func(need, lang string) Bank

	Machine func(context.Context) hardware.Machine // everything, at the start of a trial
	Sample  func(context.Context) hardware.Machine // cards and free memory, every two seconds

	Interval func(ctx context.Context, answers []scoring.Verdict) (lo, hi float64, err error)
	Paired   func(ctx context.Context, a, b []scoring.Verdict) (scoring.Pair, error)

	// Clock gives the time of the day and a time that only goes forward. Nil: those of the system.
	Clock     func() (wall time.Time, mono time.Duration)
	KeepAwake func() (release func())
}

// Statistics gives Interval and Paired of Deps, computed in the sandbox. Every question counts the same.
func Statistics(box *sandbox.Box) (func(context.Context, []scoring.Verdict) (lo, hi float64, err error), func(ctx context.Context, a, b []scoring.Verdict) (scoring.Pair, error)) {
	interval := func(ctx context.Context, v []scoring.Verdict) (lo, hi float64, err error) {
		same := map[string]string{}
		for _, x := range v {
			same[x.ID] = "all"
		}
		return scoring.Interval(ctx, box, v, same)
	}
	return interval, func(ctx context.Context, a, b []scoring.Verdict) (scoring.Pair, error) {
		return scoring.Paired(ctx, box, a, b)
	}
}

// Event is something to tell the interface: "run" (api.Run), "live" (api.Live) or "notice" (fault.Fault).
type Event struct {
	Type string
	Data any
}

var (
	errStop  = errors.New("stop asked")
	errSlept = errors.New("the PC slept")
)

// These are variables for the tests.
var (
	beat      = 2 * time.Second
	liveEvery = time.Second
	grace     = time.Second // left to a call that must end, before it is abandoned
)

const maxGap = 30 * time.Second // of the clocks between two beats: beyond, the PC slept

// Runner runs one trial at a time.
type Runner struct {
	store   *store.Store
	d       Deps
	control sync.Mutex // Start, Stop, Resume and Abandon, one at a time

	mu       sync.Mutex // the fields below
	run      api.Run
	cancel   context.CancelCauseFunc
	ended    chan struct{} // nil when nothing runs
	download *api.Download
	bps      float64 // of the last download, 0 unknown
	subs     map[chan Event]bool

	// Used by the loop only, and between two loops.
	engines map[string]*fault.Fault
	files   map[string]FileFacts
	loaded  string        // configuration on the bench, "" when there is none
	orphan  chan struct{} // closed when an abandoned call has returned
	unspent float64       // testing time that no result has recorded yet
	stumble int           // failures of ours in a row
	watch   watch
}

// New prepares the runner. A trial that the end of the program interrupted is paused.
func New(s *store.Store, d Deps) (*Runner, error) {
	if d.Clock == nil {
		begin := time.Now()
		d.Clock = func() (time.Time, time.Duration) { return time.Now().Round(0), time.Since(begin) }
	}
	r := &Runner{store: s, d: d, subs: map[chan Event]bool{}, engines: map[string]*fault.Fault{}, files: map[string]FileFacts{}}
	r.watch.clock = d.Clock
	r.run = api.Run{State: "none", LeftS: -1, Setting: []string{}, Ranking: []api.Ranked{}}
	id, err := s.OpenTrial()
	if err != nil || id == 0 {
		return r, err
	}
	w, err := s.Trial(id)
	if err != nil {
		return nil, err
	}
	if w.State == store.Running {
		if err := s.SetState(id, store.Paused, nil); err != nil {
			return nil, err
		}
		w.State = store.Paused
	}
	r.run = r.state(look(r.view(w)))
	return r, nil
}

func (r *Runner) state(s *study) api.Run {
	run := s.run()
	if s.State == store.Running || s.State == store.Paused {
		r.mu.Lock()
		bps := r.bps
		r.mu.Unlock()
		run.LeftS = s.left(bps)
	}
	return run
}

// view adds to a trial what is known of this PC.
func (r *Runner) view(w store.Whole) View {
	v := View{Whole: w, Bank: bankOf(w, r.d.Bank(w.Need.Need, w.Need.TestLang)), Files: map[string]FileFacts{}, Variants: r.variants(w.Need, w.Machine), Engines: r.engines}
	for _, c := range w.Candidates {
		if c.Paths == nil {
			continue
		}
		if _, known := r.files[c.ModelID]; !known {
			r.files[c.ModelID] = r.d.Facts(c.Offer, c.Paths)
		}
		v.Files[c.ModelID] = r.files[c.ModelID]
	}
	return v
}

// variants lists those of the engine to try, best first: the processor alone when the user asked for it.
func (r *Runner) variants(n api.Need, m hardware.Machine) []string {
	if n.Processor {
		return []string{cpu}
	}
	return r.d.Variants(m)
}

// Start begins a trial of the models of a plan.
func (r *Runner) Start(need api.Need, plan api.Plan) error {
	r.control.Lock()
	defer r.control.Unlock()
	if _, ok := choice.Exchanges[need.Need]; !ok || !slices.Contains([]string{"express", "full", "night"}, need.Formula) ||
		!slices.Contains([]choice.Priority{choice.Fast, choice.Balanced, choice.Best}, choice.Priority(need.Priority)) || need.TestLang == "" {
		return fault.New("need.missing", nil)
	}
	if len(plan.Problems) > 0 {
		return &plan.Problems[0]
	}
	var offers, spares []models.Offer
	faults := map[string]*fault.Fault{}
	for _, m := range plan.Models {
		switch {
		case m.Removed:
			continue
		case m.Spare:
			spares = append(spares, m.Offer)
		default:
			offers = append(offers, m.Offer)
		}
		if train := m.Offer.CtxTrain; train > 0 && train < plan.Ctx {
			faults[m.Offer.ID] = fault.New("model.ctx", nil, "need", plan.Ctx, "max", train)
		}
	}
	if len(offers) == 0 {
		return fault.New("plan.empty", nil)
	}
	if id, err := r.store.OpenTrial(); err != nil {
		return err
	} else if id != 0 {
		return fault.New("trial.open", nil)
	}
	bank := r.d.Bank(need.Need, need.TestLang)
	if len(bank.All) == 0 {
		return fmt.Errorf("no question for %q in %q", need.Need, need.TestLang)
	}
	pc := r.d.Machine(context.Background())
	if need.Shared {
		need.KeepMiB = KeepMiB(need, pc) // the real amount, whatever a later version advises
	} else {
		need.KeepMiB = 0
	}
	t := store.Trial{Need: need, Ctx: plan.Ctx, BankVersion: bank.Version, BankPrint: bank.Print, ListDate: r.d.ListDate, Machine: pc, BudgetS: 3600}
	if need.Formula == "night" {
		t.BudgetS = 0
	}
	id, err := r.store.CreateTrial(t, append(offers, spares...), len(offers), faults)
	if err != nil {
		return err
	}
	for _, v := range r.variants(t.Need, t.Machine) {
		if err := r.store.SetSetting(proofs(v), 0); err != nil {
			return err
		}
	}
	return r.launch(id)
}

// proofs is the setting that counts the proofs of a variant that never returned: one that freezes the PC is not tried forever.
func proofs(variant string) string { return "proofs/" + variant }

// launch starts the loop on a trial whose state is running, once the loop of the trial before has ended.
func (r *Runner) launch(id int64) error {
	if ended := r.ending(); ended != nil {
		<-ended
	}
	clear(r.engines) // the PC may have been repaired
	r.stumble, r.unspent = 0, 0
	w, err := r.store.Trial(id)
	if err != nil {
		return err
	}
	state := r.state(look(r.view(w)))
	ctx, cancel := context.WithCancelCause(context.Background())
	r.mu.Lock()
	r.cancel, r.ended = cancel, make(chan struct{})
	r.mu.Unlock()
	r.publish(state)
	log.Printf("trial %d: runs, need %+v, context %d, %d models, variants %s", id, w.Need, w.Ctx, len(w.Candidates), strings.Join(r.variants(w.Need, w.Machine), " "))
	go r.loop(ctx, id, r.ended)
	return nil
}

// ending is closed when the loop ends, nil when there is none.
func (r *Runner) ending() chan struct{} {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.ended
}

// Stop pauses the trial, in less than two seconds. What was measured stays. Nothing happens when no trial runs.
func (r *Runner) Stop() {
	r.control.Lock()
	defer r.control.Unlock()
	r.stop()
}

func (r *Runner) stop() {
	r.mu.Lock()
	cancel, ended := r.cancel, r.ended
	if ended != nil && r.run.State == store.Running {
		r.run.State = "stopping"
		r.send(Event{"run", r.run})
	}
	r.mu.Unlock()
	if ended == nil {
		return
	}
	cancel(errStop)
	<-ended
}

// Resume goes on with the paused trial.
func (r *Runner) Resume() error {
	r.control.Lock()
	defer r.control.Unlock()
	id, err := r.store.OpenTrial()
	if err != nil {
		return err
	}
	if id == 0 {
		return fault.New("trial.none", nil)
	}
	w, err := r.store.Trial(id)
	if err != nil {
		return err
	}
	if w.State == store.Running && r.ending() != nil {
		return nil
	}
	if w.BankPrint != r.d.Bank(w.Need.Need, w.Need.TestLang).Print {
		return fault.New("trial.outdated", nil) // the questions have changed with the program
	}
	if err := r.store.SetState(id, store.Running, nil); err != nil {
		return err
	}
	return r.launch(id)
}

// Abandon ends the open trial without an answer.
func (r *Runner) Abandon() error {
	r.control.Lock()
	defer r.control.Unlock()
	r.stop()
	id, err := r.store.OpenTrial()
	if err != nil || id == 0 {
		return err
	}
	if err := r.store.SetState(id, store.Abandoned, nil); err != nil {
		return err
	}
	r.publish(api.Run{State: "none", LeftS: -1, Setting: []string{}, Ranking: []api.Ranked{}})
	return nil
}

// Run is the state of the trial.
func (r *Runner) Run() api.Run {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.run
}

// Subscribe gives the events from now on, the state first. The caller must call the function when it leaves. One that reads too
// slowly loses the oldest events, never the last state.
func (r *Runner) Subscribe() (<-chan Event, func()) {
	ch := make(chan Event, 32)
	r.mu.Lock()
	defer r.mu.Unlock()
	ch <- Event{"run", r.run}
	r.subs[ch] = true
	return ch, func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		if r.subs[ch] {
			delete(r.subs, ch)
			close(ch)
		}
	}
}

func (r *Runner) publish(run api.Run) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.run = run
	r.send(Event{"run", run})
}

func (r *Runner) notice(f *fault.Fault) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.send(Event{"notice", *f})
}

// send is called with r.mu.
func (r *Runner) send(e Event) {
	for ch := range r.subs {
		if push(ch, e) && e.Type != "run" {
			push(ch, Event{"run", r.run}) // the state that was taken out may have been the last one
		}
	}
}

// push takes the oldest events out of a full channel, and tells whether a state was among them.
func push(ch chan Event, e Event) (state bool) {
	for {
		select {
		case ch <- e:
			return state
		default:
		}
		select {
		case old := <-ch:
			state = state || old.Type == "run"
		default:
		}
	}
}

// Trials lists every trial, the last one first.
func (r *Runner) Trials() ([]api.Trial, error) { return r.store.Trials() }

func (r *Runner) read(id int64) (store.Whole, error) {
	if id == 0 {
		var err error
		if id, err = r.store.LastDone(); err != nil {
			return store.Whole{}, err
		}
	}
	return r.store.Trial(id)
}

// Answer gives the answer of a trial, or of the last one done when id is 0.
func (r *Runner) Answer(id int64) (api.Answer, error) {
	w, err := r.read(id)
	if err != nil {
		return api.Answer{}, err
	}
	if w.Answer == nil {
		return api.Answer{}, fault.New("trial.none", nil)
	}
	files, err := r.store.Files()
	if err != nil {
		return api.Answer{}, err
	}
	w.Answer.Losers = losers(w, files, w.Answer.Winner.Model) // some may be deleted since
	return *w.Answer, nil
}

// Details gives everything measured in a trial, or in the last one done when id is 0.
func (r *Runner) Details(id int64) (api.Details, error) {
	w, err := r.read(id)
	if err != nil {
		return api.Details{}, err
	}
	v := View{Whole: w, Bank: bankOf(w, r.d.Bank(w.Need.Need, w.Need.TestLang)), Files: map[string]FileFacts{}, Variants: r.variants(w.Need, w.Machine)}
	for _, c := range w.Candidates {
		if c.Paths != nil {
			v.Files[c.ModelID] = r.d.Facts(c.Offer, c.Paths)
		}
	}
	if w.State == store.Done { // a variant that was not used is not to be tried
		v.Engines = map[string]*fault.Fault{}
		for _, name := range v.Variants {
			v.Engines[name] = fault.New("engine.start", nil)
		}
	}
	return look(v).details(), nil
}

// Final gives the configuration of an answer, to launch it. 0: the last one done.
func (r *Runner) Final(id int64) (measure.Config, error) {
	w, err := r.read(id)
	if err != nil {
		return measure.Config{}, err
	}
	for _, c := range w.Candidates {
		for _, row := range c.Configs {
			if row.ID == w.AnswerID {
				row.Body.Files = c.Paths
				return row.Body, nil
			}
		}
	}
	return measure.Config{}, fault.New("trial.none", nil)
}

// loop does one task after another until the end of the trial, a stop or a problem of the PC.
func (r *Runner) loop(ctx context.Context, id int64, ended chan struct{}) {
	release := r.d.KeepAwake()
	alive, over := context.WithCancel(context.Background())
	go r.live(alive)
	go r.beats(alive)

	last, err := r.steps(ctx, id)
	over()
	r.closeBench()
	release()
	if err != nil && context.Cause(ctx) != errStop {
		last.Fault = fault.Of(err)
	}
	if last.State == store.Running {
		last.State = store.Paused
		if err := r.store.SetState(id, store.Paused, last.Fault); err != nil && last.Fault == nil {
			last.Fault = fault.Of(err) // the next start of the program pauses it
		}
	}
	why := "no fault"
	if last.Fault != nil {
		why = last.Fault.Line()
	} else if last.State == store.Paused {
		why = "asked"
	}
	log.Printf("trial %d: %s, %s", id, last.State, why)
	r.mu.Lock()
	r.cancel, r.ended, r.download = nil, nil, nil
	r.run = last
	r.send(Event{"run", last})
	r.mu.Unlock()
	close(ended)
}

// steps gives the last state it knows. An error pauses the trial.
func (r *Runner) steps(ctx context.Context, id int64) (last api.Run, err error) {
	for last = r.Run(); ; {
		w, err := r.store.Trial(id)
		if err != nil {
			return last, err
		}
		s := look(r.view(w))
		last = r.state(s)
		if w.State != store.Running {
			return last, nil
		}
		last.State = store.Running
		if ctx.Err() != nil {
			return last, errStop
		}
		r.publish(last)

		task, cancel := context.WithCancelCause(ctx)
		r.watch.start(cancel)
		err = r.do(task, s)
		slept := r.watch.stop()
		cancel(nil)
		if slept {
			log.Printf("trial %d: the PC slept during a task, which starts again", id)
			r.notice(fault.New("trial.slept", nil))
			r.closeBench()
			continue
		}
		if err != nil {
			return last, err
		}
	}
}

// ours tells whether an error comes from the network or from the disk of the PC.
func ours(err error) bool {
	code := fault.Of(err).Code
	return strings.HasPrefix(code, "net.") || strings.HasPrefix(code, "disk.") || code == "engine.download" || code == "internal"
}

// do does a task and writes its result. An error is a problem of the PC or a stop: nothing is written.
func (r *Runner) do(ctx context.Context, s *study) error {
	t := s.task
	switch t.Kind {
	case Engine:
		return r.engine(ctx, t.Variant)
	case Download:
		return r.fetch(ctx, s, t)
	case Play:
		return r.play(ctx, s, t)
	case Compare:
		return r.compare(ctx, s, t)
	case Drop:
		log.Printf("trial %d: configuration %d put aside: %s", s.ID, t.ConfigID, t.Fault.Line())
		return r.store.SetConfigFault(s.ID, t.ConfigID, t.Fault, r.spent(0))
	case Pause:
		return t.Fault
	case Fail:
		return r.store.SetState(s.ID, store.Failed, t.Fault)
	case Finish:
		files, err := r.store.Files()
		if err != nil {
			return err
		}
		a := *t.Answer
		a.At = time.Now().UTC().Format(time.RFC3339)
		a.Engine = r.d.EngineName
		a.Losers = losers(s.Whole, files, a.Winner.Model)
		return r.store.Finish(s.ID, t.ConfigID, a)
	}
	return fmt.Errorf("unknown task %q", t.Kind)
}

// spent gives the testing time to record with a result.
func (r *Runner) spent(seconds float64) float64 {
	seconds += r.unspent
	r.unspent = 0
	return seconds
}

// call runs f, which ends soon after ctx. When it does not, it is abandoned: the next call waits for it.
func (r *Runner) call(ctx context.Context, f func() error) error {
	if r.orphan != nil {
		select {
		case <-r.orphan:
			r.orphan = nil
		case <-ctx.Done():
			return context.Cause(ctx)
		}
	}
	result := make(chan error, 1)
	go func() { result <- f() }()
	select {
	case err := <-result:
		return err
	case <-ctx.Done():
	}
	select {
	case err := <-result:
		return err
	case <-time.After(grace):
	}
	r.orphan = make(chan struct{})
	go func(done chan struct{}) { <-result; close(done) }(r.orphan)
	return context.Cause(ctx)
}

func (r *Runner) closeBench() {
	r.loaded = ""
	closed, before := make(chan struct{}), r.orphan
	go func() {
		r.d.Bench.Close()
		if before != nil {
			<-before
		}
		close(closed)
	}()
	select {
	case <-closed:
		r.orphan = nil
	case <-time.After(grace / 2):
		r.orphan = closed
	}
}

func (r *Runner) progress(model string) Progress {
	return func(done, total, bytesPerSec int64) {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.download = &api.Download{Model: model, Done: done, Total: total, BPS: float64(bytesPerSec)}
		if bytesPerSec > 0 {
			r.bps = float64(bytesPerSec) // for the estimates
		}
	}
}

// endProgress says how far it went.
func (r *Runner) endProgress() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	d := r.download
	if r.download = nil; d == nil {
		return "nothing to fetch"
	}
	return fmt.Sprintf("%d of %d MiB, %.1f MB/s", d.Done>>20, d.Total>>20, max(0, d.BPS)/1e6)
}

func (r *Runner) engine(ctx context.Context, variant string) error {
	begin := time.Now()
	refuse := func(err error) {
		log.Printf("engine %s: refused after %.1f s: %s", variant, time.Since(begin).Seconds(), fault.Of(err).Line())
		r.engines[variant] = fault.Of(err)
		r.notice(fault.Of(err))
	}
	dead := 0
	if _, err := r.store.Setting(proofs(variant), &dead); err != nil {
		return err
	}
	if dead >= deadStarts {
		refuse(fault.New("engine.dies", nil, "variant", variant))
		return nil
	}
	log.Printf("engine %s: install", variant)
	err := r.call(ctx, func() error { return r.d.Install(ctx, variant, r.progress("engine")) })
	fetched := r.endProgress()
	if ctx.Err() != nil {
		return context.Cause(ctx)
	}
	if err != nil {
		if ours(err) {
			log.Printf("engine %s: install failed after %.1f s, %s: %s", variant, time.Since(begin).Seconds(), fetched, fault.Of(err).Line())
			return err
		}
		refuse(err)
		return nil
	}
	log.Printf("engine %s: in place after %.1f s, %s", variant, time.Since(begin).Seconds(), fetched)
	if err := r.store.SetSetting(proofs(variant), dead+1); err != nil {
		return err
	}
	begin = time.Now()
	err = r.call(ctx, func() error { return r.d.Prove(ctx, variant) })
	if err := r.store.SetSetting(proofs(variant), 0); err != nil {
		return err
	}
	if ctx.Err() != nil {
		return context.Cause(ctx)
	}
	if err != nil {
		refuse(err)
		return nil
	}
	log.Printf("engine %s: computes right, checked in %.1f s", variant, time.Since(begin).Seconds())
	r.engines[variant] = nil
	return nil
}

func (r *Runner) fetch(ctx context.Context, s *study, t Task) error {
	c := s.candidateRow(t.Candidate)
	var paths []string
	var mine bool
	begin := time.Now()
	log.Printf("download of %s: start, %d MiB", c.ModelID, c.Offer.DownloadBytes()>>20)
	err := r.call(ctx, func() (err error) {
		paths, mine, err = r.d.Download(ctx, c.Offer, r.progress(t.Model))
		return err
	})
	end := fmt.Sprintf("after %.1f s, %s", time.Since(begin).Seconds(), r.endProgress())
	if err == nil {
		log.Printf("download of %s: %d files there %s, ours: %v", c.ModelID, len(paths), end, mine)
	} else {
		log.Printf("download of %s: stopped %s: %s", c.ModelID, end, fault.Of(err).Line())
	}
	if err != nil {
		if ctx.Err() != nil {
			return context.Cause(ctx)
		}
		if ours(err) && !(c.Spare && s.answers()) { // without a spare, the trial still has its answer
			return err
		}
		return r.store.SetCandidateFault(c.ID, fault.Of(err))
	}
	var files []store.File
	if mine {
		for i, f := range c.Offer.Files[:min(len(c.Offer.Files), len(paths))] {
			files = append(files, store.File{Path: paths[i], ModelID: c.ModelID, SHA256: f.SHA256, Size: f.Size})
		}
	}
	return r.store.SetPaths(c.ID, paths, files)
}

// answers tells whether one of the models can already be given as the answer.
func (s *study) answers() bool {
	return slices.ContainsFunc(s.Candidates, func(c store.Candidate) bool { m := s.model(&c); return m.out == nil && m.speed.done })
}

func (s *study) candidateRow(id int64) *store.Candidate {
	for i := range s.Candidates {
		if s.Candidates[i].ID == id {
			return &s.Candidates[i]
		}
	}
	return nil
}

func (r *Runner) play(ctx context.Context, s *study, t Task) error {
	_, begin := r.d.Clock()
	took := func() float64 { _, now := r.d.Clock(); return (now - begin).Seconds() }
	told := func(what, format string, args ...any) {
		log.Printf("trial %d: %s of %s: %s", s.ID, what, t.Config.Line(), fmt.Sprintf(format, args...))
	}

	name := fmt.Sprint(t.Candidate, " ", t.Stage, " ", key(t.Config))
	config, fresh := t.ConfigID, false
	if r.loaded != name {
		if c := s.candidateRow(t.Candidate); t.Stage == measure.Triage && t.ConfigID == 0 && len(c.Configs) > 0 {
			if from := c.Configs[len(c.Configs)-1].Body.Variant; from != t.Variant {
				r.notice(fault.New("engine.changed", nil, "model", c.Offer.Name, "from", from, "to", t.Variant))
			}
		}
		id, err := r.store.CountStart(t.Candidate, t.Stage, key(t.Config), t.Config)
		if err != nil {
			return err
		}
		r.loaded, config, fresh = "", id, true
		var l measure.Loaded
		err = r.call(ctx, func() (err error) { l, err = r.d.Bench.Load(ctx, t.Config); return err })
		if err != nil && ctx.Err() == nil {
			flt, model := errors.AsType[*fault.Fault](err)
			if model && worked(s.candidateRow(t.Candidate), t.Config) { // the PC has changed, not the model
				model = false
				if flt.Code == "model.memory" || flt.Code == "model.ram" {
					err = fault.New("card.busy", flt) // another program took the memory
				}
			}
			if model {
				told("start", "refused after %.1f s: %s", took(), flt.Line())
				return r.store.SetConfigFault(s.ID, id, flt, r.spent(took()))
			}
		}
		if err != nil {
			told("start", "failed after %.1f s, not because of the model: %s", took(), fault.Of(err).Line())
			if err := r.store.UncountStart(id); err != nil {
				return err
			}
			if ctx.Err() != nil {
				return context.Cause(ctx)
			}
			r.unspent += took()
			r.closeBench()
			if r.stumble++; r.stumble >= 2 {
				return err
			}
			return nil // once more
		}
		told("start", "%s", l.Line())
		if err := r.store.SetLoaded(id, l); err != nil {
			return err
		}
		r.loaded = name
	}

	var got measure.Reading
	err := r.call(ctx, func() (err error) { got, err = r.d.Bench.Play(ctx, t.Step); return err })
	if err == nil && !r.watch.gap() {
		r.stumble = 0
		log.Printf("trial %d: %s: %s", s.ID, t.Step.Line(), got.Line())
		return r.store.AddStep(s.ID, config, t.Step, got, r.spent(took()))
	}
	told(t.Step.Line(), "not finished after %.1f s: %v", took(), cmp.Or(err, context.Cause(ctx)))
	if ctx.Err() != nil {
		if fresh {
			if err := r.store.UncountStart(config); err != nil {
				return err
			}
		}
		return context.Cause(ctx)
	}
	// The engine died. The start stays counted: the second one without any step puts the configuration aside.
	r.unspent += took()
	r.closeBench()
	return nil
}

func (r *Runner) compare(ctx context.Context, s *study, t Task) error {
	_, begin := r.d.Clock()
	a, b := verdicts(s.row(t.A), t.Passes), verdicts(s.row(t.B), t.Passes)
	c := store.Comparison{A: t.A, B: t.B, Passes: t.Passes}
	var err error
	for range 2 { // the sandbox may have been stopped from outside
		err = r.call(ctx, func() error {
			if t.A == t.B {
				lo, hi, err := r.d.Interval(ctx, a)
				c.Pair = choice.Pair{Lo: lo, Hi: hi, N: len(a)}
				return err
			}
			p, err := r.d.Paired(ctx, a, b)
			c.Pair = choice.Pair(p)
			return err
		})
		if ctx.Err() != nil {
			return context.Cause(ctx)
		}
		if err == nil {
			break
		}
	}
	if err != nil {
		c.Pair, c.Fault = choice.Pair{}, fault.New("sandbox.off", err)
		log.Printf("trial %d: %s", s.ID, c.Fault.Line())
		r.notice(c.Fault)
	}
	_, now := r.d.Clock()
	log.Printf("trial %d: comparison of %d and %d after %d passes, %.1f s: %+v", s.ID, t.A, t.B, t.Passes, (now - begin).Seconds(), c.Pair)
	return r.store.AddComparison(s.ID, c, r.spent((now - begin).Seconds()))
}

func (s *study) row(id int64) *store.Config {
	for i := range s.Candidates {
		for j := range s.Candidates[i].Configs {
			if row := &s.Candidates[i].Configs[j]; row.ID == id {
				return row
			}
		}
	}
	return &store.Config{}
}

// beats watches the clocks, alone: a call that is slow to answer must not look like a sleep.
func (r *Runner) beats(ctx context.Context) {
	pulse := time.NewTicker(beat)
	defer pulse.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-pulse.C:
			r.watch.gap()
		}
	}
}

// live tells every second what the model does.
func (r *Runner) live(ctx context.Context) {
	second := time.NewTicker(liveEvery)
	defer second.Stop()
	var pc hardware.Machine
	sampled := time.Time{}
	for {
		select {
		case <-ctx.Done():
			return
		case <-second.C:
			if time.Since(sampled) >= 2*liveEvery {
				pc, sampled = r.d.Sample(ctx), time.Now()
			}
			l := api.Live{Live: r.d.Bench.Live(), Cards: append([]hardware.Card{}, pc.Cards...), RAMFreeMiB: pc.RAMFreeMiB}
			r.mu.Lock()
			if r.download != nil {
				d := *r.download
				l.Download = &d
			}
			if ctx.Err() == nil { // the last state is the last event
				r.send(Event{"live", l})
			}
			r.mu.Unlock()
		}
	}
}

// watch notices that the PC slept during a task: the clock of the wall went on while the program did not.
type watch struct {
	clock func() (time.Time, time.Duration)

	mu     sync.Mutex
	wall   time.Time
	mono   time.Duration
	cancel context.CancelCauseFunc // of the task, nil between two tasks
	slept  bool
}

func (w *watch) start(cancel context.CancelCauseFunc) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.wall, w.mono = w.clock()
	w.cancel, w.slept = cancel, false
}

// gap looks at the clocks, and tells whether the PC slept since the start of the task. On some systems the second clock counts
// the sleep too: a long time between two beats says the same.
func (w *watch) gap() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.cancel == nil {
		return false
	}
	wall, mono := w.clock()
	real, own := wall.Sub(w.wall), mono-w.mono
	w.wall, w.mono = wall, mono
	if real-own > maxGap || own > maxGap+beat {
		w.slept = true
		w.cancel(errSlept)
	}
	return w.slept
}

func (w *watch) stop() bool {
	w.gap()
	w.mu.Lock()
	defer w.mu.Unlock()
	w.cancel = nil
	return w.slept
}
