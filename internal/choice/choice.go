// Package choice holds the rules that pick a model and its settings. Pure functions: no file, no clock, no engine.
package choice

import (
	"cmp"
	"math"
	"slices"
	"time"
)

type Priority string

const (
	Fast     Priority = "fast"
	Balanced Priority = "balanced"
	Best     Priority = "quality"
)

// Exchange is the typical exchange of a need, in tokens.
type Exchange struct{ Read, Write int }

// Exchanges gives the exchange of each need, by the names of package measure.
var Exchanges = map[string]Exchange{
	"chat":      {500, 300},
	"documents": {12000, 500},
	"code":      {6000, 800},
	"tools":     {3000, 150},
	"reason":    {500, 1500},
}

const (
	MinTPS    = 8.0  // tokens per second written, included: below, a model is too slow to be used
	FewScored = 8    // with fewer scored questions, the triage does not judge a model on its answers
	FewCommon = 10   // with fewer common questions, a comparison separates nobody
	SameTime  = 5    // percent: a smaller difference between two times is a tie
	MinGain   = 1.03 // a setting that gains less is ignored
	epsilon   = 1e-9 // 51/60 reaches 0.85
)

// Candidate is a model with its settings, once measured.
type Candidate struct {
	ID       string
	Right    int // questions answered right, averaged over the passes
	Asked    int // questions scored; 0: Score means nothing
	Score    float64
	WriteTPS float64
	Time     time.Duration // of the typical exchange
	SizeMiB  int
	Out      string // code of the reason it was put aside, "" otherwise
}

// Choice is the answer.
type Choice struct {
	Winner         string
	Tied           []string // not separated from the winner by the measure
	BelowThreshold bool     // nobody reached the threshold of the priority
	AllSlow        bool     // nobody reached the minimal speed
	Faster         string   // "" when nobody is
	Fairer         string   // "" when nobody is
}

// Pair compares two sets of answers to the same questions.
type Pair struct {
	Delta, Lo, Hi float64 // a - b
	N             int
	Significant   bool
}

// Better tells whether a is measurably better than b.
func (p Pair) Better() bool { return p.Significant && p.Delta > 0 && p.N >= FewCommon }

// Time is the duration of an exchange. thinkTokens is the average number of tokens thought before an answer: the user waits
// for them too. A speed that is not known gives the longest duration there is.
func Time(e Exchange, readTPS, writeTPS, thinkTokens float64) time.Duration {
	if readTPS <= 0 || writeTPS <= 0 {
		return math.MaxInt64
	}
	s := float64(e.Read)/readTPS + (float64(e.Write)+max(0, thinkTokens))/writeTPS
	return time.Duration(s * float64(time.Second))
}

// Threshold is the score a model must reach, 0 when the priority has none.
func Threshold(p Priority) float64 {
	switch p {
	case Balanced:
		return 0.85
	case Fast:
		return 0.75
	}
	return 0
}

// Reaches compares a score with a threshold.
func Reaches(score, threshold float64) bool { return score >= threshold-epsilon }

// Wrong tells whether a model failed most of the questions of the triage. With too few scored questions, nobody did.
func Wrong(asked int, score float64) bool { return asked >= FewScored && score < 0.5-epsilon }

// Suits tells whether Express can stop at a model: it is quick enough, and got two thirds of the scored questions right.
func Suits(c Candidate) bool {
	return c.Out == "" && c.WriteTPS >= MinTPS && (c.Asked < FewScored || c.Score >= 2.0/3-epsilon)
}

// Triage puts aside the models that failed most of their questions, and those that are too slow when a quicker one is left. When
// that would leave nobody, the best of them stays: a trial where a model ran has an answer.
func Triage(cs []Candidate) []Candidate {
	in, out := slices.Clone(cs), slices.Clone(cs)
	in = slices.DeleteFunc(in, func(c Candidate) bool { return c.Out != "" })
	fast := slices.ContainsFunc(in, func(c Candidate) bool { return c.WriteTPS >= MinTPS && !Wrong(c.Asked, c.Score) })
	left := false
	for i := range out {
		c := &out[i]
		switch {
		case c.Out != "":
		case c.WriteTPS < MinTPS && fast:
			c.Out = "model.slow"
		case Wrong(c.Asked, c.Score):
			c.Out = "model.wrong"
		default:
			left = true
		}
	}
	if !left && len(in) > 0 {
		best := slices.MinFunc(in, byScore).ID
		out[slices.IndexFunc(out, func(c Candidate) bool { return c.ID == best })].Out = ""
	}
	return out
}

// Finalists gives at most n models: the best score, then the shortest times among the others, or for the best quality the
// best scores.
func Finalists(p Priority, cs []Candidate, n int) []string {
	cs = slices.DeleteFunc(slices.Clone(cs), func(c Candidate) bool { return c.Out != "" })
	slices.SortStableFunc(cs, byScore)
	if p != Best && len(cs) > 1 {
		slices.SortStableFunc(cs[1:], byTime)
	}
	var ids []string
	for _, c := range cs[:min(n, len(cs))] {
		ids = append(ids, c.ID)
	}
	return ids
}

func byTime(a, b Candidate) int {
	return cmp.Or(cmp.Compare(a.Time, b.Time), cmp.Compare(b.Score, a.Score), cmp.Compare(a.ID, b.ID))
}

func byScore(a, b Candidate) int {
	return cmp.Or(cmp.Compare(b.Score, a.Score), byTime(a, b))
}

// Choose picks the winner. better(a, b) tells whether a is measurably better than b; it is asked only for the pairs that matter.
func Choose(p Priority, cs []Candidate, better func(a, b string) bool) Choice {
	var ch Choice
	in := slices.DeleteFunc(slices.Clone(cs), func(c Candidate) bool { return c.Out != "" })
	if len(in) == 0 {
		return ch
	}
	usable := slices.DeleteFunc(slices.Clone(in), func(c Candidate) bool { return c.WriteTPS < MinTPS })
	if len(usable) == 0 {
		usable, ch.AllSlow = in, true
	}
	group := usable // when nobody has a score, only the time counts
	if scored := slices.DeleteFunc(slices.Clone(usable), unscored); len(scored) > 0 {
		threshold := Threshold(p)
		group = nil
		if threshold > 0 {
			group = slices.DeleteFunc(slices.Clone(scored), func(c Candidate) bool { return !Reaches(c.Score, threshold) })
			ch.BelowThreshold = len(group) == 0
		}
		if len(group) == 0 {
			group = notWorse(scored, better)
		}
	}
	// Compared with the shortest time only, so that ties do not make a chain.
	shortest := slices.MinFunc(group, byTime).Time.Milliseconds()
	group = slices.DeleteFunc(slices.Clone(group), func(c Candidate) bool {
		return c.Time.Milliseconds() != shortest && c.Time.Milliseconds()*100 >= shortest*(100+SameTime)
	})
	group = notWorse(group, better)
	slices.SortFunc(group, func(a, b Candidate) int {
		return cmp.Or(cmp.Compare(a.SizeMiB, b.SizeMiB), byScore(a, b))
	})
	ch.Winner = group[0].ID
	for _, c := range group[1:] {
		ch.Tied = append(ch.Tied, c.ID)
	}
	ch.Faster, ch.Fairer = Others(ch.Winner, cs, better)
	return ch
}

func unscored(c Candidate) bool { return c.Asked == 0 }

// notWorse keeps the best score and the candidates that the measure does not separate from it.
func notWorse(cs []Candidate, better func(a, b string) bool) []Candidate {
	lead := slices.MinFunc(cs, byScore)
	return slices.DeleteFunc(slices.Clone(cs), func(c Candidate) bool {
		return c.ID != lead.ID && !unscored(c) && !unscored(lead) && better(lead.ID, c.ID)
	})
}

// Others gives the two other choices: the fastest of the candidates that are clearly faster than the winner, and the best of
// those that are measurably better. "" when there is none.
func Others(winner string, cs []Candidate, better func(a, b string) bool) (faster, fairer string) {
	at := slices.IndexFunc(cs, func(c Candidate) bool { return c.ID == winner })
	if at < 0 {
		return "", ""
	}
	w := cs[at]
	var f, g *Candidate
	for i := range cs {
		c := &cs[i]
		if c.ID == winner || c.Out != "" {
			continue
		}
		if c.Time.Milliseconds()*(100+SameTime) <= w.Time.Milliseconds()*100 && (f == nil || byTime(*c, *f) < 0) {
			f = c
		}
		if !unscored(*c) && !unscored(w) && c.Score > w.Score && (g == nil || byScore(*c, *g) < 0) && better(c.ID, w.ID) {
			g = c
		}
	}
	if f != nil {
		faster = f.ID
	}
	if g != nil {
		fairer = g.ID
	}
	return faster, fairer
}

// Dropped tells whether a setting that may change the answers must be refused: they are measurably worse, or their score
// falls below the threshold. after is the pair "after - before".
func Dropped(p Priority, after Pair, scoreBefore, scoreAfter float64) bool {
	threshold := Threshold(p)
	return after.Hi < 0 || Reaches(scoreBefore, threshold) && !Reaches(scoreAfter, threshold)
}
