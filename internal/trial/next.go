// Package trial runs a trial: a pure function says what to do next from what the store holds, and a loop does it.
package trial

import (
	"maps"
	"slices"
	"strconv"
	"strings"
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

const (
	finalists  = 2
	passes     = 3     // of the questions, when the time allows
	deadStarts = 2     // starts without any step after which a configuration is put aside
	longCtx    = 32768 // from this context, hidden codes check that the model finds what it reads
	readTokens = 4000  // the reading that is the same for every need
	cpu        = "cpu"
)

// windows are the bigger contexts that a night tries on the winner.
var windows = []int{32768, 131072, 262144}

// Bank is what a trial knows of the questions of its need, in its language.
type Bank struct {
	Version, Print string
	Triage         []string          // ids of the short list
	All            []string          // ids of every question, those of the triage too
	Families       map[string]string // by id
}

// FileFacts is what the tuning reads in the file of a model.
type FileFacts struct {
	Blocks int // 0 unknown
	MTP    bool
}

// View is everything the next task depends on.
type View struct {
	store.Whole
	Bank     Bank
	Files    map[string]FileFacts    // by model, once downloaded
	Variants []string                // of the engine, best first
	Engines  map[string]*fault.Fault // variants tried since the program started; nil: it works
}

// Kinds of task.
const (
	Engine   = "engine"   // install a variant and prove it
	Download = "download" // the files of a model
	Play     = "step"     // load the configuration when it is not there, and play one step
	Compare  = "compare"  // the statistics of A against B, or of A alone when B is A
	Drop     = "drop"     // put aside a configuration that kills its engine
	Pause    = "pause"    // the PC must be repaired first
	Fail     = "fail"     // there is nothing left to try
	Finish   = "finish"   // write the answer
)

// Task is one thing to do. Its result is written in one transaction.
type Task struct {
	Kind      string
	Phase     string // of api.Run
	Variant   string
	Candidate int64
	Model     string
	Stage     string // of the configuration
	Config    measure.Config
	ConfigID  int64 // 0 for a configuration that was never started
	Step      measure.Step
	A, B      int64
	Passes    int // passes of the questions to compare; 0: the triage only
	Fault     *fault.Fault
	Answer    *api.Answer
}

// Next says what to do. It is a pure function: the same view gives the same task, and a trial resumes by asking again.
func Next(v View) Task { return look(v).task }

// model is where a candidate stands in the triage.
type model struct {
	cand  *store.Candidate
	row   *store.Config  // its starting configuration, nil before it is started
	body  measure.Config // of row, or of the start to make
	speed speed
	score score // of the triage
	out   *fault.Fault
}

type speed struct {
	read, write, ttft float64
	done              bool
	fault             *fault.Fault
}

// score sums up the answers of a configuration. A question counts as its pass rate, and every question the same.
type score struct {
	value                 float64 // -1 when nothing is scored
	asked, unscored, cuts int
	think                 float64 // tokens thought before an answer
}

func (s score) right() int { return int(max(0, s.value)*float64(s.asked) + 0.5) }

// entry is a model with a way to run it, among which the winner is chosen.
type entry struct {
	*model
	row    *store.Config // that answered the questions
	passes int
	score  score
	speed  speed
}

func (e *entry) id() string { return id(e.row) }

func id(row *store.Config) string { return strconv.FormatInt(row.ID, 10) }

// study is a view that was read up to the first thing that is not done.
type study struct {
	View
	task        Task
	done, total int  // steps of the phase
	spares      bool // some are left: the trial does not have to do with the models it has

	models    []*model
	entries   []*entry // the finalists, then the winner with its thoughts
	passes    int      // complete, for every finalist
	pick      choice.Choice
	winner    *entry
	tries     []try         // of both rounds
	planned   int           // tries
	thought   bool          // the winner was measured with its thoughts, or never will be
	tuned     bool          // the tuning is over
	baseline  *store.Config // the start, measured again in the second round
	final     *store.Config // the configuration of the answer
	finalSpd  speed
	finalScr  *score // when the control measured it again
	gain      float64
	notes     []fault.Fault
	missing   *Task        // a comparison that the choice asked for
	statFault *fault.Fault // the last comparison that could not be computed
}

type try struct {
	round    int
	settings []string
	row      *store.Config
	speed    speed
	fault    *fault.Fault
	kept     bool
}

func look(v View) *study {
	s := &study{View: v}
	s.task = s.plan()
	return s
}

func (s *study) priority() choice.Priority { return choice.Priority(s.Need.Priority) }
func (s *study) exchange() choice.Exchange { return choice.Exchanges[s.Need.Need] }
func (s *study) night() bool               { return s.Need.Formula == "night" }
func (s *study) express() bool             { return s.Need.Formula == "express" }

func (s *study) note(code string, kv ...any) { s.notes = append(s.notes, *fault.New(code, nil, kv...)) }

// plan is the order of a trial.
func (s *study) plan() Task {
	// The spares come in one at a time, while nobody suits.
	all := s.Candidates
	for n := 1; ; n++ {
		for n < len(all) && !all[n].Spare {
			n++
		}
		s.Candidates, s.spares = all[:min(n, len(all))], n < len(all)
		if t, wait := s.prepare(); wait {
			return t
		}
		if t, wait := s.triage(); wait {
			return t
		}
		if !s.spares || s.suits() {
			break
		}
	}
	if s.express() {
		s.takeBest()
	} else if t, wait := s.quality(); wait {
		return t
	}
	if t, wait := s.tune(); wait {
		return t
	}
	s.tuned = true
	if s.night() {
		if t, wait := s.reach(); wait {
			return t
		}
	}
	a := s.answer()
	if s.missing != nil {
		return *s.missing
	}
	return Task{Kind: Finish, Phase: "done", ConfigID: s.final.ID, Answer: &a}
}

// prepare finds an engine that works, then the files.
func (s *study) prepare() (Task, bool) {
	active := 0
	for i := range s.Candidates {
		c := &s.Candidates[i]
		if c.Fault != nil {
			continue
		}
		active++
		if len(c.Configs) > 0 {
			continue // it says itself which variant it needs
		}
		variant, ok := s.variantAfter("")
		if !ok {
			t := Task{Kind: Fail, Phase: "engine", Fault: fault.New("engine.start", nil)}
			for _, v := range s.Variants {
				t.Fault = s.Engines[v]
			}
			if slices.ContainsFunc(s.Candidates, func(c store.Candidate) bool { return len(c.Configs) > 0 }) {
				t.Kind = Pause // an engine worked before
			}
			return t, true
		}
		if _, tried := s.Engines[variant]; !tried {
			s.total = 1
			return Task{Kind: Engine, Phase: "engine", Variant: variant}, true
		}
	}
	s.done, s.total = 0, active
	var next *Task
	for i := range s.Candidates {
		c := &s.Candidates[i]
		switch {
		case c.Fault != nil:
		case c.Paths != nil:
			s.done++
		case next == nil:
			next = &Task{Kind: Download, Phase: "download", Candidate: c.ID, Model: c.ModelID}
		}
	}
	if next != nil {
		return *next, true
	}
	return Task{}, false
}

// variantAfter gives the first variant after another one that is not known to fail.
func (s *study) variantAfter(after string) (string, bool) {
	for _, v := range s.Variants[slices.Index(s.Variants, after)+1:] {
		if s.Engines[v] == nil {
			return v, true
		}
	}
	return "", false
}

// work is a step to play on a configuration, done or not.
type work struct {
	cand  *store.Candidate
	stage string // of the configuration
	body  measure.Config
	row   *store.Config
	step  measure.Step
}

// next gives the first work that is not done.
func (s *study) next(phase string, list []work) (Task, bool) {
	s.done, s.total = 0, len(list)
	var first *work
	for i := range list {
		if w := &list[i]; w.row != nil && reading(w.row, w.step) != nil {
			s.done++
		} else if first == nil {
			first = w
		}
	}
	if first == nil {
		return Task{}, false
	}
	return s.play(phase, *first), true
}

func (s *study) play(phase string, w work) Task {
	t := Task{Kind: Play, Phase: phase, Variant: w.body.Variant, Candidate: w.cand.ID, Model: w.cand.ModelID, Stage: w.stage, Config: w.body, Step: w.step}
	t.Step.Lang = s.Need.TestLang
	if w.row != nil {
		t.ConfigID = w.row.ID
		if w.row.StartsOpen >= deadStarts {
			t.Kind, t.Fault = Drop, fault.New("engine.dies", nil, "model", w.cand.Offer.Name)
			return t
		}
	}
	if why, tried := s.Engines[w.body.Variant]; !tried {
		t.Kind = Engine
	} else if why != nil { // it worked when this trial began
		t.Kind, t.Fault = Pause, why
	}
	return t
}

// reading finds what a step gave. The stage has no part in it: the questions of the triage count in the first pass.
func reading(row *store.Config, st measure.Step) *measure.Reading {
	for i := range row.Steps {
		if g := &row.Steps[i]; g.Kind == st.Kind && g.Item == st.Item && g.Pass == st.Pass {
			return &g.Reading
		}
	}
	return nil
}

func failed(r *measure.Reading) bool {
	return r != nil && (r.Fault != nil || r.State == sandbox.Failed || r.State == sandbox.TimedOut)
}

func find(c *store.Candidate, stage string, body measure.Config) *store.Config {
	k := key(body)
	for i := range c.Configs {
		if r := &c.Configs[i]; r.Stage == stage && r.Key == k {
			return r
		}
	}
	return nil
}

// worked tells whether this model was already loaded with these settings, whatever the stage: a start that fails now says
// nothing about it. Its thoughts change nothing to the memory it takes.
func worked(c *store.Candidate, body measure.Config) bool {
	body.Think = false
	k := key(body)
	return slices.ContainsFunc(c.Configs, func(r store.Config) bool {
		r.Body.Think = false
		return r.Loaded != nil && key(r.Body) == k
	})
}

// key names a configuration inside a stage of a model. It holds no path.
func key(c measure.Config) string {
	return strings.Join([]string{c.Variant, strconv.Itoa(c.Ctx), "think=" + strconv.FormatBool(c.Think), strings.Join(c.Settings, "+")}, " ")
}

// KeepMiB is the memory that a need leaves to the other programs of this PC, for the plan and for the trial.
func KeepMiB(n api.Need, m hardware.Machine) int {
	return models.KeepMiB(usable(n, m), n.Shared, n.KeepMiB)
}

// usable is the PC without its cards when the need leaves them alone.
func usable(n api.Need, m hardware.Machine) hardware.Machine {
	if n.Processor {
		m.Cards = nil
	}
	return m
}

func (s *study) config(c *store.Candidate, variant string, think bool, settings ...choice.Setting) measure.Config {
	keep := KeepMiB(s.Need, s.Machine)
	body := measure.Config{ModelID: c.ModelID, Files: c.Paths, Variant: variant, Ctx: s.Ctx, Think: think, Sampling: c.Offer.Sampling,
		KeepMiB: keep, FitMiB: models.FitTarget(usable(s.Need, s.Machine), keep), Settings: []string{}, Args: []string{}}
	return with(body, settings...)
}

func with(body measure.Config, settings ...choice.Setting) measure.Config {
	body.Settings, body.Args = slices.Clone(body.Settings), slices.Clone(body.Args)
	for _, x := range settings {
		body.Settings, body.Args = append(body.Settings, x.Name), append(body.Args, x.Args...)
	}
	return body
}

// model reads where a candidate stands. Its last start counts: the ones before gave a wrong answer or did not fit.
func (s *study) model(c *store.Candidate) *model {
	m := &model{cand: c, out: c.Fault, score: score{value: -1}, speed: speed{read: -1, write: -1, ttft: -1}}
	if m.out != nil {
		return m
	}
	think := c.Offer.Thinking == "always"
	var last *store.Config
	for i := range c.Configs {
		if c.Configs[i].Stage == measure.Triage {
			last = &c.Configs[i]
		}
	}
	if last == nil {
		variant, _ := s.variantAfter("")
		m.body = s.config(c, variant, think)
		return m
	}
	m.row, m.body = last, s.config(c, last.Body.Variant, think)
	compressed := slices.Contains(last.Body.Settings, choice.CacheQ8)
	if compressed {
		m.body = with(m.body, choice.Q8())
	}
	if last.Fault != nil {
		if last.Fault.Code == "model.memory" && !c.Offer.Experts && !compressed {
			m.row, m.body = nil, with(m.body, choice.Q8())
			return m
		}
		m.out = last.Fault
		return m
	}
	if failed(reading(last, checkStep)) {
		variant, ok := s.variantAfter(last.Body.Variant)
		if !ok {
			m.out = fault.New("engine.gibberish", nil, "model", c.Offer.Name)
			return m
		}
		m.row, m.body = nil, s.config(c, variant, think)
		return m
	}
	m.speed = s.speedOf(last)
	m.out = m.speed.fault
	m.score = s.scoreOf(last, 0)
	return m
}

var checkStep = measure.Step{Stage: measure.Triage, Kind: measure.Check, Pass: 1}

func (s *study) readStep(stage string) measure.Step {
	return measure.Step{Stage: stage, Kind: measure.Read, Item: strconv.Itoa(s.exchange().Read), Pass: 1}
}

// speedSteps measures the time of an exchange.
func (s *study) speedSteps(stage string) []measure.Step {
	list := []measure.Step{{Stage: stage, Kind: measure.Warmup, Pass: 1}}
	for pass := 1; pass <= 3; pass++ {
		list = append(list, measure.Step{Stage: stage, Kind: measure.Write, Pass: pass})
	}
	if stage == measure.Triage {
		list = append([]measure.Step{checkStep}, list...)
		list = append(list, measure.Step{Stage: stage, Kind: measure.Read, Item: strconv.Itoa(readTokens), Pass: 1})
	}
	return append(list, s.readStep(stage))
}

func (s *study) speedOf(row *store.Config) speed {
	v := speed{read: -1, write: -1, ttft: -1, fault: row.Fault}
	var writes []float64
	for _, st := range row.Steps {
		switch st.Kind {
		case measure.Write:
			writes = append(writes, st.Reading.WriteTPS)
		case measure.Read:
			if st.Item == s.readStep("").Item {
				v.read, v.ttft = st.Reading.ReadTPS, st.Reading.TTFTS
			}
		case measure.Warmup, measure.Check:
		default:
			continue
		}
		if st.Reading.Fault != nil && v.fault == nil {
			v.fault = st.Reading.Fault
		}
	}
	if len(writes) == 3 {
		slices.Sort(writes)
		v.write = writes[1]
	}
	v.done = v.read >= 0 && v.write >= 0
	return v
}

// counts tells whether a step is a question of the first passes; pass 0 is the triage alone.
func counts(st store.Step, passes int) bool {
	return st.Kind == measure.Question && (passes == 0 && st.Stage == measure.Triage || passes > 0 && st.Pass <= passes)
}

// verdicts gives the answers of the first passes.
func verdicts(row *store.Config, passes int) []scoring.Verdict {
	var out []scoring.Verdict
	for _, st := range row.Steps {
		if !counts(st, passes) {
			continue
		}
		state := st.Reading.State
		if state == "" {
			state = sandbox.Failed // the model failed before it gave an answer
		}
		out = append(out, scoring.Verdict{ID: st.Item, State: state, Partial: st.Reading.Partial})
	}
	return out
}

// scoreOf reads the first passes only, the thoughts too: what the triage gave does not move while the quality is measured.
func (s *study) scoreOf(row *store.Config, passes int) score {
	out := score{value: -1}
	type tally struct{ right, asked int }
	questions := map[string]*tally{}
	for _, v := range verdicts(row, passes) {
		if v.State == sandbox.Unscored {
			out.unscored++
			continue
		}
		q := questions[v.ID]
		if q == nil {
			q = &tally{}
			questions[v.ID] = q
		}
		q.asked++
		if v.State == sandbox.Passed {
			q.right++
		}
	}
	if out.asked = len(questions); out.asked > 0 {
		out.value = 0
		for _, id := range slices.Sorted(maps.Keys(questions)) { // the last digit of a sum depends on its order
			q := questions[id]
			out.value += float64(q.right) / float64(q.asked)
		}
		out.value /= float64(out.asked)
	}
	thoughts, answers := 0, 0
	for _, st := range row.Steps {
		if counts(st, passes) {
			answers++
			thoughts += st.Reading.ThinkTokens
			if st.Reading.Cut {
				out.cuts++
			}
		}
	}
	if answers > 0 {
		out.think = float64(thoughts) / float64(answers)
	}
	return out
}

func questions(ids []string, stage string, pass int) []measure.Step {
	var out []measure.Step
	for _, id := range ids {
		out = append(out, measure.Step{Stage: stage, Kind: measure.Question, Item: id, Pass: pass})
	}
	return out
}

func (m *model) works(stage string, steps []measure.Step) (out []work) {
	for _, st := range steps {
		out = append(out, work{m.cand, stage, m.body, m.row, st})
	}
	return out
}

func (m *model) slow() bool { return m.speed.done && m.speed.write < choice.MinTPS }

// long tells whether the questions of a model would take more than the whole time of the Full formula: a model that spills out
// of a small card, or that thinks at length. minutes: the least they would take. The model that began the questions of the
// quality is a finalist, and stays one.
func (s *study) long(m *model) (minutes int, yes bool) {
	if m.row == nil || slices.ContainsFunc(m.row.Steps, func(st store.Step) bool { return st.Kind == measure.Question && st.Stage != measure.Triage }) {
		return 0, false
	}
	return s.outlasts(m.row)
}

// outlasts estimates the first pass of all the questions from the first ones asked, 4 to 12: the mean of each family, times its
// questions. A family that was not asked yet counts for nothing, so the real time is longer. An answer over twice the median
// counts for twice: one that never ended says nothing of the others.
func (s *study) outlasts(row *store.Config) (minutes int, yes bool) {
	if s.express() || s.night() || row == nil || missing(row, s.Bank.All, 1) == 0 {
		return 0, false
	}
	var walls []float64
	byFamily := map[string][]float64{}
	for _, st := range row.Steps {
		if st.Kind == measure.Question && st.Pass == 1 && len(walls) < 12 {
			walls = append(walls, st.Reading.WallS)
			byFamily[s.Bank.Families[st.Item]] = append(byFamily[s.Bank.Families[st.Item]], st.Reading.WallS)
		}
	}
	if len(walls) < 4 {
		return 0, false
	}
	slices.Sort(walls)
	most := 2 * walls[(len(walls)-1)/2]
	total := 0.0
	for _, id := range s.Bank.All {
		if sample := byFamily[s.Bank.Families[id]]; len(sample) > 0 {
			sum := 0.0
			for _, v := range sample {
				sum += min(v, most)
			}
			total += sum / float64(len(sample))
		}
	}
	return int(total / 60), total > float64(s.BudgetS)
}

// wrong tells whether a model failed the triage, once it is over for it.
func (s *study) wrong(m *model) bool {
	return missing(m.row, s.Bank.Triage, 1) == 0 && choice.Wrong(m.score.asked, m.score.value)
}

// suits tells whether one of the models is good enough to leave the spares alone.
func (s *study) suits() bool {
	return slices.ContainsFunc(s.models, func(m *model) bool {
		return m.out == nil && m.speed.done && choice.Suits(s.candidate(m, m.score, m.speed))
	})
}

// triage measures every model at the context of the need. The questions of a slow model, and those that a long one has left,
// wait: they are asked only when no quicker model is left, those of the long ones first.
func (s *study) triage() (Task, bool) {
	s.models = nil
	for i := range s.Candidates {
		s.models = append(s.models, s.model(&s.Candidates[i]))
	}
	short := questions(s.Bank.Triage, measure.Triage, 1)
	var list, lasting, waiting []work
	fast, usable := false, false
	for _, m := range s.models {
		if m.out != nil {
			continue
		}
		list = append(list, m.works(measure.Triage, s.speedSteps(measure.Triage))...)
		if m.slow() {
			waiting = append(waiting, m.works(measure.Triage, short)...)
		} else if _, long := s.long(m); long {
			usable = usable || !s.wrong(m)
			lasting = append(lasting, m.works(measure.Triage, short)...)
		} else {
			fast = fast || !s.wrong(m)
			list = append(list, m.works(measure.Triage, short)...)
		}
	}
	if !fast {
		if s.spares {
			return Task{}, false // the next model may be quicker
		}
		list = append(list, lasting...)
		if !usable {
			list = append(list, waiting...)
		}
	}
	if t, wait := s.next("triage", list); wait {
		return t, true
	}

	cs := make([]choice.Candidate, len(s.models))
	for i, m := range s.models {
		cs[i] = s.candidate(m, m.score, m.speed)
		if m.out != nil {
			cs[i].Out = m.out.Code
		}
	}
	alive := false
	for i, c := range choice.Triage(cs) {
		m := s.models[i]
		switch {
		case m.out != nil:
		case c.Out == "model.slow":
			m.out = fault.New(c.Out, nil, "tps", m.speed.write, "min", choice.MinTPS)
		case c.Out == "model.wrong":
			m.out = fault.New(c.Out, nil, "right", m.score.right(), "asked", m.score.asked)
		default:
			alive = true
		}
	}
	if !alive && s.spares {
		return Task{}, false
	}
	s.dropLong()
	if !alive {
		return Task{Kind: Fail, Phase: "triage", Fault: fault.New("trial.nobody", nil, "models", len(s.models))}, true
	}
	for _, m := range s.models {
		if m.out == nil {
			if t, wait := s.interval("triage", m.row, 0); wait {
				return t, true
			}
		}
	}
	return Task{}, false
}

// dropLong puts aside the models whose questions would outlast the formula, when a quicker one is left. When they all would,
// the best one stays alone.
func (s *study) dropLong() {
	var longs []*model
	quick := false
	for _, m := range s.alive() {
		if _, long := s.long(m); long {
			longs = append(longs, m)
		} else {
			quick = true
		}
	}
	best := ""
	if !quick && len(longs) > 0 {
		best = choice.Finalists(s.priority(), s.triaged(), 1)[0]
	}
	for _, m := range longs {
		if minutes, _ := s.long(m); id(m.row) != best {
			m.out = fault.New("model.long", nil, "minutes", minutes)
		}
	}
}

// candidate is a model for the rules. Its ID is the one of its configuration.
func (s *study) candidate(m *model, sc score, v speed) choice.Candidate {
	c := choice.Candidate{Right: sc.right(), Asked: sc.asked, Score: max(0, sc.value), WriteTPS: v.write,
		Time: choice.Time(s.exchange(), v.read, v.write, sc.think), SizeMiB: m.cand.Offer.WeightsMiB()}
	if m.row != nil {
		c.ID = id(m.row)
	}
	return c
}

func (s *study) alive() (out []*model) {
	for _, m := range s.models {
		if m.out == nil {
			out = append(out, m)
		}
	}
	return out
}

func (s *study) triaged() (cs []choice.Candidate) {
	for _, m := range s.alive() {
		cs = append(cs, s.candidate(m, m.score, m.speed))
	}
	return cs
}

// takeBest ends the choice after the triage: the quality is not measured. The best score wins, then the shortest time.
func (s *study) takeBest() {
	best := choice.Finalists(s.priority(), s.triaged(), 1)[0]
	for _, m := range s.alive() {
		if id(m.row) == best {
			s.winner = &entry{model: m, row: m.row, score: m.score, speed: m.speed}
		}
	}
	s.pick = choice.Choice{Winner: best, AllSlow: s.winner.slow()}
}

// comparison finds statistics that were computed. The pair b, a is the opposite of a, b.
func (s *study) comparison(a, b int64, passes int) *store.Comparison {
	for _, c := range s.Comparisons {
		if c.Passes != passes {
			continue
		}
		if c.A == a && c.B == b {
			return &c
		}
		if c.A == b && c.B == a {
			c.Pair.Delta, c.Pair.Lo, c.Pair.Hi = -c.Pair.Delta, -c.Pair.Hi, -c.Pair.Lo
			return &c
		}
	}
	return nil
}

// interval asks for the margin of a score.
func (s *study) interval(phase string, row *store.Config, passes int) (Task, bool) {
	if s.scoreOf(row, passes).asked == 0 || s.comparison(row.ID, row.ID, passes) != nil {
		return Task{}, false
	}
	return s.compare(phase, row, row, passes), true
}

func (s *study) compare(phase string, a, b *store.Config, passes int) Task {
	return Task{Kind: Compare, Phase: phase, Model: a.Body.ModelID, A: a.ID, B: b.ID, Passes: passes}
}

// bounds is the margin of a score, -1 when it is not known.
func (s *study) bounds(row *store.Config, passes int) (lo, hi float64) {
	c := s.comparison(row.ID, row.ID, passes)
	if c == nil {
		return -1, -1
	}
	if c.Fault != nil {
		s.statFault = c.Fault
		return -1, -1
	}
	return c.Pair.Lo, c.Pair.Hi
}

// better tells whether a is measurably better than b. Without the comparison, it asks for it and the choice is not used. When
// the comparison failed, the scores decide and the answer says so: a failure is not a tie.
func (s *study) better(a, b string) bool {
	x, y := s.entry(a), s.entry(b)
	if x == nil || y == nil {
		return false // the quality of one of them is not measured
	}
	n := min(x.passes, y.passes)
	c := s.comparison(x.row.ID, y.row.ID, n)
	if c == nil {
		if s.missing == nil {
			t := s.compare("quality", x.row, y.row, n)
			s.missing = &t
		}
		return false
	}
	if c.Fault != nil {
		s.statFault = c.Fault
		return x.score.value > y.score.value
	}
	return c.Pair.Better()
}

func (s *study) entry(id string) *entry {
	for _, e := range s.entries {
		if e.id() == id {
			return e
		}
	}
	return nil
}

// more tells whether a pass must be played. A pass that began is ended: a part of a pass compares nothing.
func (s *study) more(pass int, rows ...*store.Config) bool {
	if pass == 1 || s.night() || s.SpentS < float64(s.BudgetS) {
		return true
	}
	for _, row := range rows {
		if row != nil && slices.ContainsFunc(row.Steps, func(st store.Step) bool { return st.Kind == measure.Question && st.Pass == pass }) {
			return true
		}
	}
	return false
}

// quality asks every question to the finalists, and chooses.
func (s *study) quality() (Task, bool) {
	var last []*model
	for _, name := range choice.Finalists(s.priority(), s.triaged(), finalists) {
		for _, m := range s.alive() {
			if id(m.row) == name {
				last = append(last, m)
			}
		}
	}
	var list []work
	if s.Ctx >= longCtx {
		needles := []measure.Step{{Stage: measure.Quality, Kind: measure.Needles, Item: strconv.Itoa(s.Ctx), Pass: 1}}
		for _, m := range last {
			list = append(list, m.works(measure.Triage, needles)...)
		}
		if t, wait := s.next("quality", list); wait {
			s.total += len(last) * len(s.Bank.All)
			return t, true
		}
		forgets := func(m *model) bool { return failed(reading(m.row, needles[0])) }
		if slices.ContainsFunc(last, func(m *model) bool { return !forgets(m) }) {
			for _, m := range last {
				if forgets(m) {
					m.out = fault.New("model.forgets", nil, "ctx", s.Ctx)
				}
			}
			last = slices.DeleteFunc(last, forgets)
		} else {
			s.note("model.forgets", "ctx", s.Ctx)
		}
	}
	var rows []*store.Config
	for _, m := range last {
		rows = append(rows, m.row)
	}
	for pass := 1; pass <= passes && s.more(pass, rows...); pass++ {
		for i := range last { // the model that ends a pass begins the next one: fewer starts
			m := last[i]
			if pass%2 == 1 {
				m = last[len(last)-1-i]
			}
			list = append(list, m.works(measure.Triage, questions(s.Bank.All, measure.Quality, pass))...)
		}
		t, wait := s.next("quality", list)
		if s.night() {
			s.total += (passes - pass) * len(last) * len(s.Bank.All)
		}
		if wait {
			return t, true
		}
		for _, m := range last {
			if t, wait := s.interval("quality", m.row, pass); wait {
				return t, true
			}
		}
		s.passes = pass
	}
	for _, m := range last {
		s.entries = append(s.entries, &entry{model: m, row: m.row, passes: s.passes, score: s.scoreOf(m.row, s.passes), speed: m.speed})
	}
	if t, wait := s.choose(); wait {
		return t, true
	}
	if s.thinks(s.winner.model) {
		if t, wait := s.think(); wait {
			return t, true
		}
		s.thought = true
		return s.choose()
	}
	s.thought = true
	return Task{}, false
}

func (s *study) choose() (Task, bool) {
	var cs []choice.Candidate
	for _, e := range s.entries {
		c := s.candidate(e.model, e.score, e.speed)
		c.ID = e.id()
		cs = append(cs, c)
	}
	s.pick = choice.Choose(s.priority(), cs, s.better)
	if s.missing != nil {
		return *s.missing, true
	}
	s.winner = s.entry(s.pick.Winner)
	return Task{}, false
}

// thinks tells whether a model is measured with and without its thoughts.
func (s *study) thinks(m *model) bool {
	return !s.express() && s.Need.Need == measure.Reason && m.cand.Offer.Thinking == "switchable"
}

func (s *study) thinking(m *model) (measure.Config, *store.Config) {
	body := m.body
	body.Think = true
	return body, find(m.cand, measure.Quality, body)
}

// think adds the winner that thinks before it answers. It is the same engine with the same settings: only the length of the
// answers changes, and their quality.
func (s *study) think() (Task, bool) {
	w := s.winner
	body, row := s.thinking(w.model)
	before := s.total // of the quality without thoughts
	if row != nil && row.Fault != nil {
		s.note("think.off", "model", w.cand.Offer.Name) // the engine died: the thoughts were never compared
		return Task{}, false
	}
	if minutes, yes := s.outlasts(row); yes {
		s.note("think.long", "model", w.cand.Offer.Name, "minutes", minutes)
		return Task{}, false
	}
	var list []work
	e := &entry{model: w.model, row: row, speed: w.speed}
	// The questions of the triage first: they hold every family, and tell how long the whole would last.
	order := slices.Clone(s.Bank.Triage)
	for _, id := range s.Bank.All {
		if !slices.Contains(order, id) {
			order = append(order, id)
		}
	}
	for pass := 1; pass <= s.passes && s.more(pass, row); pass++ {
		for _, st := range questions(order, measure.Quality, pass) {
			list = append(list, work{w.cand, measure.Quality, body, row, st})
		}
		t, wait := s.next("quality", list)
		s.done, s.total = s.done+before, s.total+before
		if wait {
			return t, true
		}
		if t, wait := s.interval("quality", row, pass); wait {
			return t, true
		}
		e.passes = pass
	}
	e.score = s.scoreOf(row, e.passes)
	s.entries = append(s.entries, e)
	return Task{}, false
}

// time is the exchange of the winner with other speeds.
func (s *study) time(v speed) time.Duration {
	return choice.Time(s.exchange(), v.read, v.write, s.winner.score.think)
}

// tune looks for better settings of the winner, and checks that they do not harm its answers.
func (s *study) tune() (Task, bool) {
	w := s.winner
	base := w.body
	base.Think = w.row.Body.Think
	s.final, s.finalSpd = w.row, w.speed

	first := choice.Round1(s.facts(w.model))
	s.planned = len(first) + 3
	settings := map[string]choice.Setting{}
	var measured []choice.Try
	for _, x := range first {
		settings[x.Name] = x
		t, wait := s.try(1, []string{x.Name}, with(base, x))
		if wait {
			return t, true
		}
		if last := s.tries[len(s.tries)-1]; last.fault == nil {
			measured = append(measured, choice.Try{Settings: last.settings, Time: s.time(last.speed)})
		}
	}
	second := choice.Round2(s.time(w.speed), measured)
	s.planned = len(first) + len(second)
	if len(second) == 0 {
		return Task{}, false
	}
	measured = nil
	for _, names := range second {
		var group []choice.Setting
		for _, n := range names {
			group = append(group, settings[n])
		}
		t, wait := s.try(2, names, with(base, group...))
		if wait {
			return t, true
		}
		last := &s.tries[len(s.tries)-1]
		switch {
		case len(names) == 0 && last.fault != nil:
			return Task{}, false // nothing to compare with: the start that was measured first stays
		case len(names) == 0:
			s.baseline = last.row
		case last.fault == nil:
			measured = append(measured, choice.Try{Settings: names, Time: s.time(last.speed)})
		}
	}
	start := s.time(s.speedOf(s.baseline))
	best, gain, ok := choice.Keep(start, measured)
	if ok && slices.Contains(best.Settings, choice.CacheQ8) {
		t, wait, refused := s.control(s.tried(best.Settings).row)
		if wait {
			return t, true
		}
		if refused {
			s.finalScr = nil
			s.note("tune.refused", "settings", choice.CacheQ8)
			best, gain, ok = choice.Keep(start, slices.DeleteFunc(measured, func(t choice.Try) bool { return slices.Contains(t.Settings, choice.CacheQ8) }))
		}
	}
	if ok {
		kept := s.tried(best.Settings)
		kept.kept = true
		s.final, s.finalSpd, s.gain = kept.row, kept.speed, gain
	}
	return Task{}, false
}

// tried finds a try of the second round.
func (s *study) tried(settings []string) *try {
	for i := range s.tries {
		if t := &s.tries[i]; t.round == 2 && slices.Equal(t.settings, settings) {
			return t
		}
	}
	return nil
}

func (s *study) try(round int, names []string, body measure.Config) (Task, bool) {
	stage := measure.Tune1
	if round == 2 {
		stage = measure.Tune2
	}
	row := find(s.winner.cand, stage, body)
	if row == nil || row.Fault == nil {
		var list []work
		for _, st := range s.speedSteps(stage) {
			list = append(list, work{s.winner.cand, stage, body, row, st})
		}
		t, wait := s.next("tune", list)
		s.done, s.total = len(s.tries), s.planned
		if wait && (row == nil || s.speedOf(row).fault == nil) {
			return t, true
		}
	}
	v := s.speedOf(row)
	s.tries = append(s.tries, try{round: round, settings: names, row: row, speed: v, fault: v.fault})
	return Task{}, false
}

// control measures the quality again with a compressed cache.
func (s *study) control(row *store.Config) (t Task, wait, refused bool) {
	n := min(s.controlPasses(), s.winner.passes)
	var list []work
	for pass := 1; pass <= n; pass++ {
		for _, st := range questions(s.Bank.All, measure.Control, pass) {
			list = append(list, work{s.winner.cand, measure.Tune2, row.Body, row, st})
		}
	}
	for i := range list {
		list[i].body.Files = s.winner.cand.Paths
	}
	if t, wait := s.next("control", list); wait {
		return t, true, false
	}
	if t, wait := s.interval("control", row, n); wait {
		return t, true, false
	}
	before, after := s.scoreOf(s.winner.row, n), s.scoreOf(row, n)
	if before.asked == 0 || after.asked == 0 {
		return Task{}, false, true
	}
	c := s.comparison(row.ID, s.winner.row.ID, n)
	if c == nil {
		return s.compare("control", row, s.winner.row, n), true, false
	}
	if c.Fault != nil { // nothing proves that the answers are as good
		s.statFault = c.Fault
		return Task{}, false, true
	}
	s.finalScr = &after
	return Task{}, false, choice.Dropped(s.priority(), c.Pair, before.value, after.value)
}

// facts is what the choice of the settings depends on.
func (s *study) facts(w *model) choice.Facts {
	offer, file := w.cand.Offer, s.Files[w.cand.ModelID]
	f := choice.Facts{Read: s.exchange().Read, SizeMiB: offer.WeightsMiB(), Blocks: file.Blocks, MTP: file.MTP, Card: w.body.Variant != cpu,
		Spills: where(offer, w.row) == "spill", FreeMiB: -1, Threads: s.Machine.Threads, FastCores: s.Machine.FastCores,
		KeepCache: s.express() || slices.Contains(w.body.Settings, choice.CacheQ8)}
	if l := w.row.Loaded; f.Blocks == 0 && l != nil {
		f.Blocks = max(0, l.TotalLayers-1) // the output counts as a layer
	}
	cuda := strings.HasPrefix(w.body.Variant, "cuda")
	var cards []hardware.Card
	for _, c := range s.Machine.Cards {
		if c.Usable() && (!cuda || c.Vendor == "nvidia") {
			cards = append(cards, c)
		}
	}
	slices.SortFunc(cards, func(a, b hardware.Card) int { return strings.Compare(a.ID, b.ID) }) // the order of CUDA_DEVICE_ORDER=PCI_BUS_ID
	for i, c := range cards {
		if c.FreeMiB < 0 {
			f.FreeMiB, f.OneCard = -1, nil
			break
		}
		free := max(0, c.FreeMiB-w.body.KeepMiB)
		f.FreeMiB = max(0, f.FreeMiB) + free
		if cuda && len(cards) > 1 && free >= choice.NeedMiB(f.SizeMiB) { // the order of the cards is known for CUDA only
			f.OneCard = append(f.OneCard, i)
		}
	}
	return f
}

// where tells what computes: "card", "spill" when a part of the weights is in the memory of the PC, or "ram". Nothing spills
// on a Mac: such a start is refused.
func where(o models.Offer, row *store.Config) string {
	if row.Body.Variant == cpu {
		return "ram"
	}
	if row.Loaded == nil {
		return "card"
	}
	placed := 0.0
	for _, mib := range row.Loaded.CardMiB {
		placed += mib
	}
	// The layers of a model with experts count as placed even when their experts are not.
	if row.Loaded.CardLayers < row.Loaded.TotalLayers || o.Experts && placed > 0 && placed < 0.9*float64(o.WeightsMiB()) {
		return "spill"
	}
	return "card"
}

// windows are the bigger contexts to try on a model.
func (s *study) windows(c *store.Candidate) []int {
	return slices.DeleteFunc(slices.Clone(windows), func(n int) bool { return n <= s.Ctx || n > c.Offer.CtxTrain })
}

// reach looks for the longest text in which the winner still finds what is hidden.
func (s *study) reach() (Task, bool) {
	found := 0
	for _, n := range s.windows(s.winner.cand) {
		body := s.final.Body
		body.Files, body.Ctx = s.winner.cand.Paths, n
		row := find(s.winner.cand, measure.Night, body)
		if row != nil && row.Fault != nil {
			break
		}
		st := measure.Step{Stage: measure.Night, Kind: measure.Needles, Item: strconv.Itoa(n), Pass: 1}
		if t, wait := s.next("control", []work{{s.winner.cand, measure.Night, body, row, st}}); wait {
			return t, true
		}
		if r := reading(row, st); failed(r) || r.State == sandbox.Unscored {
			break
		}
		found = n
	}
	if found > 0 {
		s.note("model.reach", "ctx", found)
	}
	return Task{}, false
}
