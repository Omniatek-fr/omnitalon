package trial

import (
	"cmp"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/Omniatek-fr/omnitalon/internal/api"
	"github.com/Omniatek-fr/omnitalon/internal/choice"
	"github.com/Omniatek-fr/omnitalon/internal/fault"
	"github.com/Omniatek-fr/omnitalon/internal/measure"
	"github.com/Omniatek-fr/omnitalon/internal/sandbox"
	"github.com/Omniatek-fr/omnitalon/internal/store"
)

// rank describes a model with what is known of it. passes is 0 for the score of the triage.
func (s *study) rank(m *model, row *store.Config, sc score, v speed, passes int) api.Ranked {
	r := api.Ranked{Model: m.cand.ModelID, Name: m.cand.Offer.Name, Score: sc.value, Lo: -1, Hi: -1, Asked: sc.asked,
		ReadTPS: v.read, WriteTPS: v.write, TTFTS: v.ttft, TimeS: -1, UsedMiB: -1, Out: m.out}
	if v.done && v.read > 0 && v.write > 0 {
		r.TimeS = choice.Time(s.exchange(), v.read, v.write, sc.think).Seconds()
	}
	if row != nil {
		if sc.asked > 0 {
			r.Lo, r.Hi = s.bounds(row, passes)
		}
		if row.Loaded != nil && row.Body.Variant != cpu && row.Loaded.CardUsedMiB > 0 {
			r.UsedMiB = row.Loaded.CardUsedMiB
		}
	}
	return r
}

// best is the entry of a model that counts: the winner, or its quality without thoughts.
func (s *study) best(m *model) *entry {
	if s.winner != nil && s.winner.model == m {
		return s.winner
	}
	for _, e := range s.entries {
		if e.model == m {
			return e
		}
	}
	return nil
}

// ranking is provisional until the winner is known: the best first, the models put aside last.
func (s *study) ranking() []api.Ranked {
	out := []api.Ranked{}
	for _, m := range s.models {
		if m.out == nil && !m.speed.done {
			continue
		}
		if e := s.best(m); e != nil {
			r := s.rank(m, e.row, e.score, e.speed, e.passes)
			if e == s.winner && s.final != nil {
				r = s.finalRank()
			}
			out = append(out, r)
			continue
		}
		out = append(out, s.rank(m, m.row, m.score, m.speed, 0))
	}
	place := func(r api.Ranked) int {
		switch {
		case r.Out != nil:
			return 2
		case s.winner != nil && s.winner.cand.ModelID == r.Model:
			return 0
		}
		return 1
	}
	slices.SortStableFunc(out, func(a, b api.Ranked) int {
		return cmp.Or(cmp.Compare(place(a), place(b)), cmp.Compare(b.Score, a.Score), cmp.Compare(a.TimeS, b.TimeS))
	})
	return out
}

// finalRank is the winner with the settings of the answer.
func (s *study) finalRank() api.Ranked {
	w := s.winner
	sc := w.score
	r := s.rank(w.model, w.row, sc, s.finalSpd, w.passes)
	if s.finalScr != nil {
		r.Score, r.Asked = s.finalScr.value, s.finalScr.asked
		r.Lo, r.Hi = s.bounds(s.final, min(w.passes, s.controlPasses()))
	}
	if l := s.final.Loaded; l != nil && s.final.Body.Variant != cpu && l.CardUsedMiB > 0 {
		r.UsedMiB = l.CardUsedMiB
	}
	return r
}

// unmeasured moves the score of the triage apart: so few questions give an idea, and no quality.
func unmeasured(r api.Ranked) api.Ranked {
	if r.Score >= 0 && r.Asked > 0 {
		r.First = &api.Tally{Right: score{value: r.Score, asked: r.Asked}.right(), Asked: r.Asked}
	}
	r.Score, r.Lo, r.Hi, r.Asked = -1, -1, -1, 0
	return r
}

func option(r api.Ranked, m *model, row *store.Config) api.Option {
	o := m.cand.Offer
	return api.Option{Ranked: r, Quant: o.Quant, Variant: row.Body.Variant, Think: row.Body.Think,
		Settings: append([]string{}, row.Body.Settings...), Where: where(o, row)}
}

// answer is the conclusion. It is not complete when s.missing is set.
func (s *study) answer() api.Answer {
	w := s.winner
	threshold := choice.Threshold(s.priority())
	a := api.Answer{TrialID: s.ID, Need: s.Need, Ctx: s.Ctx, Tuned: len(s.tries) > 0, GainPct: math.Round(s.gain*1000) / 10,
		Threshold: threshold, Below: s.pick.BelowThreshold, AllSlow: s.pick.AllSlow, Tied: []string{}, Others: []api.Ranked{},
		Machine: s.Machine, Bank: s.BankVersion, Notes: []fault.Fault{}, Losers: []api.Present{}}

	// The others were not tuned; the winner is compared with them as it will run.
	var cs []choice.Candidate
	shown := map[string]api.Option{}
	for _, m := range s.models {
		if m.out != nil {
			continue
		}
		if !slices.ContainsFunc(s.entries, func(e *entry) bool { return e.model == m }) {
			c := s.candidate(m, score{value: -1, think: m.score.think}, m.speed)
			cs = append(cs, c)
			shown[c.ID] = option(unmeasured(s.rank(m, m.row, m.score, m.speed, 0)), m, m.row)
		}
	}
	for _, e := range s.entries {
		c := s.candidate(e.model, e.score, e.speed)
		c.ID = e.id()
		if e == w {
			c.Time = s.time(s.finalSpd)
		}
		cs = append(cs, c)
		shown[c.ID] = option(s.rank(e.model, e.row, e.score, e.speed, e.passes), e.model, e.row)
	}
	faster, fairer := choice.Others(w.id(), cs, s.better)
	if o, ok := shown[faster]; ok {
		a.Faster = &o
	}
	if o, ok := shown[fairer]; ok {
		a.Fairer = &o
	}
	for _, name := range s.pick.Tied {
		a.Tied = append(a.Tied, shown[name].Name)
	}

	win := s.finalRank()
	if s.express() {
		win = unmeasured(win)
	}
	a.Winner = option(win, w.model, s.final)
	for _, r := range s.ranking() {
		if r.Model == w.cand.ModelID {
			continue
		}
		if !slices.ContainsFunc(s.entries, func(e *entry) bool { return e.cand.ModelID == r.Model }) {
			r = unmeasured(r)
		}
		a.Others = append(a.Others, r)
	}

	if s.Machine.Best() != nil && !s.Machine.Monitored {
		s.note("card.unmonitored")
	}
	if s.Machine.CardsUnread {
		s.note("card.unread")
	}
	if first := w.cand.Configs[0].Body.Variant; first != w.row.Body.Variant {
		s.note("engine.changed", "model", w.cand.Offer.Name, "from", first, "to", w.row.Body.Variant)
	}
	sc := w.score
	if s.finalScr != nil {
		sc = *s.finalScr
	}
	if choice.Wrong(sc.asked, sc.value) {
		s.note("quality.poor", "right", sc.right(), "asked", sc.asked)
	}
	if !s.express() {
		if s.passes < passes {
			s.note("trial.budget", "passes", s.passes, "of", passes)
		}
		if sc.cuts > 0 {
			s.note("model.cut", "cut", sc.cuts)
		}
	}
	if n := s.unscored(); s.statFault != nil || n > 0 {
		s.note("sandbox.off", "unscored", n)
	}
	a.Notes = append(a.Notes, s.notes...)
	return a
}

// unscored counts the answers without a score, of every model that was compared.
func (s *study) unscored() (n int) {
	for _, m := range s.models {
		if m.out == nil && !slices.ContainsFunc(s.entries, func(e *entry) bool { return e.model == m }) {
			n += m.score.unscored
		}
	}
	for _, e := range s.entries {
		n += e.score.unscored
	}
	if s.finalScr != nil {
		n += s.finalScr.unscored
	}
	return n
}

// controlPasses is the number of passes of the control.
func (s *study) controlPasses() int {
	if s.night() {
		return passes
	}
	return 1
}

// run is the state shown while a trial goes on.
func (s *study) run() api.Run {
	t := s.task
	r := api.Run{ID: s.ID, State: s.State, Need: s.Need, Phase: t.Phase, Model: t.Model, Setting: append([]string{}, t.Config.Settings...),
		Done: s.done, Total: s.total, LeftS: -1, Ranking: s.ranking(), Variant: t.Variant, Fault: s.Fault}
	if r.Variant == "" {
		if s.winner != nil {
			r.Variant = s.winner.row.Body.Variant
		} else if len(s.models) > 0 && s.models[0].row != nil {
			r.Variant = s.models[0].row.Body.Variant
		}
	}
	if s.State == store.Done {
		r.Phase, r.Done, r.Total, r.LeftS = "done", 1, 1, 0
	}
	return r
}

// cost is what the parts of a trial take with a model, in seconds.
type cost struct {
	load     float64 // a start
	speed    float64 // the steps of the triage before the questions
	spent    float64 // on them so far
	try      float64 // the steps of a try of the tuning, which reads less
	question float64
	token    float64 // to read one
	size     float64 // MiB, of the model
}

// Tokens of a question, until some are counted. They weigh as much as two questions, so that the first ones, long or short, do
// not decide alone.
const readGuess, writeGuess, thinkGuess = 400.0, 250.0, 1000.0

// typical is the mean of some values, after two guesses. A value over twice the median counts as twice: an answer
// that never ended says nothing of the next ones.
func typical(guess float64, values []float64) float64 {
	sum := 2 * guess
	if len(values) > 0 {
		sorted := slices.Sorted(slices.Values(values))
		for _, v := range values {
			sum += min(v, 2*max(guess, sorted[len(sorted)/2]))
		}
	}
	return sum / float64(2+len(values))
}

// costs gives what is known of the time of each model, from its measures: its speeds, and the tokens that the questions really
// took so far. A model that was not measured is compared with the others by its size. known is false before the first speeds.
func (s *study) costs() (of func(*model) cost, known bool) {
	var read, write []float64 // tokens of every question, thoughts apart
	for _, m := range s.models {
		if m.row == nil {
			continue
		}
		for _, st := range m.row.Steps {
			if r := st.Reading; st.Kind == measure.Question {
				read, write = append(read, float64(max(0, r.ReadTokens))), append(write, float64(max(0, r.WriteTokens-max(0, r.ThinkTokens))))
			}
		}
	}
	costs := map[*model]cost{}
	var mean cost
	n := 0
	for _, m := range s.models {
		if m.row == nil || m.row.Loaded == nil {
			continue
		}
		c := cost{load: m.row.Loaded.LoadS, size: float64(max(1, m.cand.Offer.WeightsMiB()))}
		var thoughts, walls []float64
		for _, st := range m.row.Steps {
			switch st.Kind {
			case measure.Question:
				thoughts, walls = append(thoughts, float64(max(0, st.Reading.ThinkTokens))), append(walls, st.Reading.WallS)
			case measure.Needles:
			default:
				c.spent += st.Reading.WallS
				if st.Kind != measure.Check && (st.Kind != measure.Read || st.Item == s.readStep("").Item) {
					c.try += st.Reading.WallS
				}
			}
			if st.Kind == measure.Read && st.Item == strconv.Itoa(readTokens) {
				c.token = st.Reading.WallS / readTokens
			}
		}
		if !m.speed.done || m.speed.read <= 0 || m.speed.write <= 0 {
			costs[m] = c
			continue
		}
		c.speed = c.spent
		think := 0.0
		if m.row.Body.Think {
			think = thinkGuess
		}
		c.question = typical(typical(readGuess, read)/m.speed.read+(typical(writeGuess, write)+typical(think, thoughts))/m.speed.write, walls)
		costs[m] = c
		mean = cost{load: mean.load + c.load, speed: mean.speed + c.speed, try: mean.try + c.try, question: mean.question + c.question,
			token: mean.token + c.token, size: mean.size + c.size}
		n++
	}
	return func(m *model) cost {
		c := costs[m]
		if c.speed > 0 {
			return c
		}
		k := float64(m.cand.Offer.WeightsMiB()) / mean.size // a bigger model is slower
		return cost{load: mean.load * k, speed: mean.speed * k, spent: c.spent, try: mean.try * k, question: mean.question * k, token: mean.token * k}
	}, n > 0
}

// triesLeft counts the settings that are still to try on a model. The second round exists only when a setting gains something:
// until the first one is over, it counts for half a try.
func (s *study) triesLeft(m *model) float64 {
	if m.row == nil {
		return 4
	}
	first, second := len(choice.Round1(s.facts(m))), 0.5
	if s.winner == nil {
		return float64(first) + second
	}
	var measured []choice.Try
	done := [3]int{}
	for _, t := range s.tries {
		if done[t.round]++; t.round == 1 && t.fault == nil {
			measured = append(measured, choice.Try{Settings: t.settings, Time: s.time(t.speed)})
		}
	}
	if n := len(choice.Round2(s.time(s.winner.speed), measured)); n > 0 || done[1] >= first {
		second = float64(n)
	}
	return float64(max(0, first-done[1])) + max(0, second-float64(done[2]))
}

// left estimates the seconds that remain, from the durations measured so far. bps is the speed of the last download, 0 unknown.
func (s *study) left(bps float64) int {
	if len(s.models) == 0 { // the triage has not begun
		for i := range s.Candidates {
			s.models = append(s.models, s.model(&s.Candidates[i]))
		}
	}
	of, known := s.costs()
	if !known {
		return -1
	}

	slow := func(m *model) bool { // known before the readings
		_, long := s.long(m)
		return long || m.speed.write >= 0 && m.speed.write < choice.MinTPS
	}
	quick := slices.ContainsFunc(s.models, func(m *model) bool { return m.out == nil && !slow(m) && !s.wrong(m) })
	total := 0.0
	var active []*model
	for _, m := range s.models {
		if m.out != nil {
			continue
		}
		active = append(active, m)
		if m.cand.Paths == nil {
			if bps <= 0 {
				return -1
			}
			total += float64(m.cand.Offer.DownloadBytes()) / bps
		}
		c := of(m)
		if m.row == nil {
			total += c.load
		}
		if !m.speed.done {
			total += max(0, c.speed-c.spent)
		}
		if !slow(m) || !quick && !s.spares { // the questions of a slow model are asked only when no quicker one is left
			total += c.question * float64(missing(m.row, s.Bank.Triage, 1))
		}
	}
	if len(active) == 0 {
		return -1
	}

	if all := active; quick { // the slow ones will be put aside
		active = slices.DeleteFunc(slices.Clone(all), slow)
	} else if slices.ContainsFunc(all, func(m *model) bool { _, long := s.long(m); return long }) {
		active = []*model{slices.MaxFunc(all, func(a, b *model) int { return cmp.Compare(a.score.value, b.score.value) })}
	}
	last := active[:1]
	if s.winner != nil {
		last = []*model{s.winner.model}
	}
	if !s.express() {
		rounds := s.passes
		if s.winner == nil {
			last = slices.Clone(active)
			slices.SortStableFunc(last, func(a, b *model) int { return cmp.Compare(b.score.value, a.score.value) })
			last = last[:min(finalists, len(last))]
			for rounds = 0; rounds < passes; rounds++ {
				if s.SpentS+total >= float64(s.BudgetS) && !s.more(rounds+1, rowsOf(last)...) {
					break
				}
				for _, m := range last {
					n := missing(m.row, s.Bank.All, rounds+1)
					if rounds == 0 {
						n -= missing(m.row, s.Bank.Triage, 1) // counted with the triage
					}
					if n > 0 {
						total += of(m).question*float64(n) + of(m).load
					}
				}
			}
		}
		if m := last[0]; !s.thought && s.thinks(m) {
			_, row := s.thinking(m)
			one := perQuestion(row, 4*of(m).question) // thoughts are longer than answers
			first := missing(row, s.Bank.All, 1)
			if all := len(s.Bank.All); !s.night() && one*float64(all) > float64(s.BudgetS) { // stopped after its first questions
				total += one * float64(max(0, min(12, all)-(all-first)))
			} else {
				total += one * float64(first)
				for pass := 2; pass <= rounds && (s.night() || s.SpentS+total < float64(s.BudgetS)); pass++ {
					total += one * float64(missing(row, s.Bank.All, pass))
				}
			}
		}
	}
	m := last[0]
	question := of(m).question
	if s.winner != nil {
		question = perQuestion(s.winner.row, question)
	}
	if s.task.Phase == "control" && s.task.Stage != measure.Night {
		total += question * float64(s.total-s.done)
	} else if !s.tuned {
		total += s.triesLeft(m) * (of(m).load + of(m).try)
		if strings.HasPrefix(s.task.Stage, "tune") && s.task.ConfigID != 0 { // the one in progress
			row := s.row(s.task.ConfigID)
			if row.Loaded != nil {
				total -= row.Loaded.LoadS
			}
			for _, st := range row.Steps {
				total -= st.Reading.WallS
			}
		}
		if s.winner != nil && slices.ContainsFunc(s.tries, func(t try) bool {
			return t.fault == nil && slices.Contains(t.settings, choice.CacheQ8) && choice.Gains(s.time(s.winner.speed), s.time(t.speed))
		}) {
			total += question * float64(min(s.controlPasses(), s.winner.passes)*len(s.Bank.All))
		}
	}
	if s.night() {
		for _, n := range s.windows(m.cand) {
			if !slices.ContainsFunc(m.cand.Configs, func(row store.Config) bool {
				return row.Stage == measure.Night && row.Body.Ctx == n && (row.Fault != nil || len(row.Steps) > 0)
			}) {
				total += of(m).load + of(m).token*float64(n)
			}
		}
	}
	return int(math.Ceil(max(0, total)))
}

// perQuestion is the mean time of the questions of a configuration, or another value when it has none.
func perQuestion(row *store.Config, other float64) float64 {
	took, n := 0.0, 0.0
	if row != nil {
		for _, st := range row.Steps {
			if st.Kind == measure.Question {
				took, n = took+st.Reading.WallS, n+1
			}
		}
	}
	if n == 0 {
		return other
	}
	return took / n
}

func rowsOf(ms []*model) (out []*store.Config) {
	for _, m := range ms {
		out = append(out, m.row)
	}
	return out
}

func missing(row *store.Config, ids []string, pass int) int {
	if row == nil {
		return len(ids)
	}
	n := 0
	for _, st := range questions(ids, measure.Quality, pass) {
		if reading(row, st) == nil {
			n++
		}
	}
	return n
}

// details is everything measured, for the reader who wants to check.
func (s *study) details() api.Details {
	d := api.Details{Answer: s.Answer, Models: s.ranking(), Tuning: []api.Tuning{}, Families: map[string][]api.Family{}, Command: []string{}}
	for _, m := range s.models {
		row, n := m.row, 0
		if e := s.best(m); e != nil {
			row, n = e.row, e.passes
		}
		if row != nil {
			if list := s.families(row, n); len(list) > 0 {
				d.Families[m.cand.ModelID] = list
			}
		}
	}
	if s.winner == nil {
		return d
	}
	start := s.time(s.winner.speed)
	for _, t := range s.tries {
		if t.round == 2 && s.baseline != nil {
			start = s.time(s.speedOf(s.baseline))
		}
		line := api.Tuning{Settings: append([]string{}, t.settings...), Round: t.round, ReadTPS: t.speed.read, WriteTPS: t.speed.write, TimeS: -1, Kept: t.kept, Fault: t.fault}
		if t.speed.done && t.fault == nil {
			took := s.time(t.speed)
			line.TimeS = took.Seconds()
			line.GainPct = math.Round((float64(start)/float64(took)-1)*1000) / 10
		}
		d.Tuning = append(d.Tuning, line)
	}
	if s.final != nil && s.final.Loaded != nil {
		d.Command = append(d.Command, s.final.Loaded.Command...)
	}
	return d
}

func (s *study) families(row *store.Config, passes int) []api.Family {
	type tally struct{ right, asked float64 }
	byQuestion := map[string]*tally{}
	for _, v := range verdicts(row, passes) {
		if v.State == sandbox.Unscored {
			continue
		}
		if byQuestion[v.ID] == nil {
			byQuestion[v.ID] = &tally{}
		}
		byQuestion[v.ID].asked++
		if v.State == sandbox.Passed {
			byQuestion[v.ID].right++
		}
	}
	var out []api.Family
	for _, id := range slices.Sorted(maps.Keys(byQuestion)) {
		q := byQuestion[id]
		name := s.Bank.Families[id]
		if name == "" { // a question that the bank does not hold any more
			name, _, _ = strings.Cut(id, ".")
		}
		i := slices.IndexFunc(out, func(f api.Family) bool { return f.Family == name })
		if i < 0 {
			i, out = len(out), append(out, api.Family{Family: name})
		}
		out[i].Right += q.right / q.asked
		out[i].Asked++
	}
	slices.SortFunc(out, func(a, b api.Family) int { return strings.Compare(a.Family, b.Family) })
	return out
}

// bankOf gives the questions a trial was asked, when the bank has changed since.
func bankOf(w store.Whole, now Bank) Bank {
	if w.BankPrint == now.Print {
		return now
	}
	old := Bank{Version: w.BankVersion, Print: w.BankPrint, Families: now.Families}
	add := func(list *[]string, id string) {
		if !slices.Contains(*list, id) {
			*list = append(*list, id)
		}
	}
	for _, c := range w.Candidates {
		for _, row := range c.Configs {
			for _, st := range row.Steps {
				if st.Kind == measure.Question {
					add(&old.All, st.Item)
					if st.Stage == measure.Triage {
						add(&old.Triage, st.Item)
					}
				}
			}
		}
	}
	return old
}

// losers lists the files of a trial that its answer does not need.
func losers(w store.Whole, files []store.File, winner string) []api.Present {
	out := []api.Present{}
	for _, c := range w.Candidates {
		if c.Paths == nil { // a spare that was not needed: its file, if any, belongs to another trial
			continue
		}
		size := int64(0)
		for _, f := range files {
			if f.ModelID == c.ModelID {
				size += f.Size
			}
		}
		if size > 0 && c.ModelID != winner {
			out = append(out, api.Present{ID: c.ModelID, Name: c.Offer.Name, SizeMiB: int(size >> 20), Ours: true})
		}
	}
	return out
}
