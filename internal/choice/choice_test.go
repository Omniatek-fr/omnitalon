package choice

import (
	"slices"
	"strings"
	"testing"
	"time"
)

func seconds(s float64) time.Duration { return time.Duration(s * float64(time.Second)) }

// of60 is a model that answered right to n of 60 questions.
func of60(id string, n int, tps, timeS float64, sizeMiB int) Candidate {
	return Candidate{ID: id, Right: n, Asked: 60, Score: float64(n) / 60, WriteTPS: tps, Time: seconds(timeS), SizeMiB: sizeMiB}
}

func TestTime(t *testing.T) {
	if got := Time(Exchanges["chat"], 100, 25, 0); got != 17*time.Second {
		t.Errorf("chat: %v", got)
	}
	if got := Time(Exchanges["reason"], 100, 25, 1000); got != 105*time.Second {
		t.Errorf("thoughts count: %v", got)
	}
	if Time(Exchanges["chat"], 0, 25, 0) < 1e6*time.Hour || Time(Exchanges["chat"], 100, -1, 0) < 1e6*time.Hour {
		t.Error("an unknown speed looks fast")
	}
}

func TestChoose(t *testing.T) {
	for _, c := range []struct {
		name string
		p    Priority
		sure string // pairs "AB": A is measurably better than B
		cs   []Candidate
		want Choice
		tied string
	}{
		{"1 reading counts", Balanced, "", []Candidate{of60("A", 54, 45, 19.1, 9000), of60("B", 51, 60, 23.3, 6000)}, Choice{Winner: "A"}, ""},
		{"2 below the threshold", Balanced, "", []Candidate{of60("A", 54, 30, 22.7, 9000), of60("B", 50, 60, 12, 6000)}, Choice{Winner: "A", Faster: "B"}, ""},
		{"3 fast", Fast, "AB", []Candidate{of60("A", 56, 30, 22.7, 9000), of60("B", 48, 60, 12, 6000)}, Choice{Winner: "B", Fairer: "A"}, ""},
		{"4 quality, tie", Best, "", []Candidate{of60("A", 54, 30, 22.7, 9000), of60("B", 51, 60, 19.1, 6000)}, Choice{Winner: "B"}, ""},
		{"5 quality, clear", Best, "AB", []Candidate{of60("A", 54, 30, 22.7, 9000), of60("B", 48, 60, 12, 6000)}, Choice{Winner: "A", Faster: "B"}, ""},
		{"6 same time, smaller file", Balanced, "", []Candidate{of60("A", 54, 45, 20, 9000), of60("B", 51, 45, 20.9, 6000)}, Choice{Winner: "B"}, "A"},
		{"7 exactly 5 %", Balanced, "", []Candidate{of60("A", 54, 45, 20, 9000), of60("B", 51, 45, 21, 6000)}, Choice{Winner: "A"}, ""},
		{"8 same time, clear score", Balanced, "AB", []Candidate{of60("A", 56, 45, 20.9, 9000), of60("B", 51, 45, 20, 6000)}, Choice{Winner: "A"}, ""},
		{"9 nobody reaches it", Balanced, "", []Candidate{of60("A", 48, 30, 22.7, 9000), of60("B", 45, 60, 12, 6000)}, Choice{Winner: "B", BelowThreshold: true}, ""},
		{"10 the best is slow", Best, "AB", []Candidate{of60("A", 58, 7.9, 80, 20000), of60("B", 48, 40, 12, 6000)}, Choice{Winner: "B", Fairer: "A"}, ""},
		{"11 all slow", Balanced, "", []Candidate{of60("A", 54, 6, 80, 9000), of60("B", 52, 7, 60, 6000)}, Choice{Winner: "B", AllSlow: true}, ""},
		{"12 no chain of ties", Balanced, "", []Candidate{of60("A", 54, 45, 20, 9000), of60("B", 54, 44, 20.8, 8000), of60("D", 54, 43, 21.6, 4000)}, Choice{Winner: "B"}, "A"},
		{"nobody has a score", Balanced, "", []Candidate{{ID: "A", WriteTPS: 40, Time: seconds(20)}, {ID: "B", WriteTPS: 40, Time: seconds(12)}}, Choice{Winner: "B"}, ""},
	} {
		got := Choose(c.p, c.cs, func(a, b string) bool { return strings.Contains(c.sure, a+b) })
		if tied := strings.Join(got.Tied, ""); tied != c.tied {
			t.Errorf("%s: tied %q, want %q", c.name, tied, c.tied)
		}
		got.Tied = nil
		if got.Winner != c.want.Winner || got.BelowThreshold != c.want.BelowThreshold || got.AllSlow != c.want.AllSlow ||
			got.Faster != c.want.Faster || got.Fairer != c.want.Fairer {
			t.Errorf("%s: %+v, want %+v", c.name, got, c.want)
		}
	}
}

func TestTriageAndFinalists(t *testing.T) {
	of12 := func(id string, n int, tps, timeS float64) Candidate {
		return Candidate{ID: id, Right: n, Asked: 12, Score: float64(n) / 12, WriteTPS: tps, Time: seconds(timeS)}
	}
	outs := func(cs []Candidate) (s []string) {
		for _, c := range Triage(cs) {
			s = append(s, c.Out)
		}
		return s
	}
	if got := outs([]Candidate{of12("A", 5, 40, 9), of12("B", 6, 8, 9), of12("C", 12, 7.9, 9), {ID: "D", Out: "model.memory"}}); !slices.Equal(got, []string{"model.wrong", "", "model.slow", "model.memory"}) {
		t.Errorf("%q", got)
	}
	if got := outs([]Candidate{of12("A", 10, 4, 9), of12("B", 3, 5, 9)}); !slices.Equal(got, []string{"", "model.wrong"}) {
		t.Errorf("all slow: %q", got)
	}
	few := of12("A", 0, 40, 9)
	few.Asked = 7
	if got := outs([]Candidate{few}); got[0] != "" {
		t.Errorf("7 scored questions are not enough: %q", got)
	}
	cs := []Candidate{of12("A", 9, 40, 10), of12("B", 11, 40, 30), of12("C", 10, 40, 20), of12("D", 11, 40, 25)}
	if got := Finalists(Balanced, cs, 2); !slices.Equal(got, []string{"D", "A"}) {
		t.Errorf("%q", got)
	}
	if got := Finalists(Best, cs, 2); !slices.Equal(got, []string{"D", "B"}) {
		t.Errorf("quality: %q", got)
	}
}

func names(ss []Setting) string {
	var out []string
	for _, s := range ss {
		out = append(out, s.Name)
	}
	return strings.Join(out, " ")
}

func TestRound1(t *testing.T) {
	for _, c := range []struct {
		name string
		f    Facts
		want string
	}{
		{"short texts gain nothing from a bigger batch", Facts{Read: 500, SizeMiB: 5000, Card: true, Threads: 8}, "spec/ngram"},
		{"dense, two cards", Facts{Read: 12000, SizeMiB: 5000, MTP: true, Card: true, OneCard: []int{0, 1}, Threads: 8}, "ub/1024 ub/2048 spec/ngram spec/mtp placement/gpu0 placement/gpu1"},
		// 48 x (22000 + 1536 - 11000) / 22000 = 27.4, then 6 more
		{"experts that spill", Facts{Read: 500, SizeMiB: 20000, Blocks: 48, Card: true, Spills: true, FreeMiB: 11000, Threads: 16}, "spec/ngram cache/q8 experts/28 experts/34 experts/all threads/8 threads/16"},
		{"quality cannot be checked again", Facts{Read: 500, SizeMiB: 20000, Blocks: 30, Card: true, Spills: true, FreeMiB: 1000, Threads: 16, KeepCache: true}, "spec/ngram experts/all threads/8 threads/16"},
		{"processor of a Mac: the engine begins with its performance cores", Facts{Read: 500, SizeMiB: 1000, Threads: 8, FastCores: 4}, "spec/ngram threads/8"},
		{"card of a Mac", Facts{Read: 12000, SizeMiB: 5000, Card: true, Threads: 8, FastCores: 4, FreeMiB: 9000}, "ub/1024 ub/2048 spec/ngram"},
		{"no card", Facts{Read: 500, SizeMiB: 1000, Threads: 12}, "spec/ngram threads/6 threads/12"},
	} {
		if got := names(Round1(c.f)); got != c.want {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
	}
}

func TestTuning(t *testing.T) {
	documents := Exchanges["documents"]
	start := Time(documents, 1000, 40, 0)
	batch, ngram := Try{[]string{"ub/2048"}, Time(documents, 1500, 40, 0)}, Try{[]string{"spec/ngram"}, Time(documents, 1000, 41, 0)}
	if start != seconds(24.5) || batch.Time != seconds(20.5) {
		t.Fatalf("%v %v", start, batch.Time)
	}
	round2 := Round2(start, []Try{ngram, batch})
	if len(round2) != 2 || len(round2[0]) != 0 || !slices.Equal(round2[1], []string{"ub/2048"}) {
		t.Errorf("one winner: %q", round2)
	}
	best, gain, ok := Keep(start, []Try{batch})
	if !ok || !slices.Equal(best.Settings, batch.Settings) || gain < 0.195 || gain > 0.196 {
		t.Errorf("%+v %v %v", best, gain, ok)
	}
	if Round2(start, []Try{ngram}) != nil {
		t.Error("1.3 % is not a gain")
	}
	if _, _, ok := Keep(start, []Try{ngram}); ok {
		t.Error("1.3 % is kept")
	}

	try := func(timeS float64, settings ...string) Try { return Try{settings, seconds(timeS)} }
	round2 = Round2(seconds(100), []Try{try(90, "ub/1024"), try(85, "ub/2048"), try(80, CacheQ8), try(95, "threads/8"), try(99, "spec/ngram")})
	want := [][]string{{}, {CacheQ8, "ub/2048", "threads/8"}, {CacheQ8}, {"ub/2048", "threads/8"}}
	if !slices.EqualFunc(round2, want, slices.Equal) {
		t.Errorf("%q, want %q", round2, want)
	}
	best, _, _ = Keep(seconds(100), []Try{try(70, "ub/2048", "threads/8"), try(72, "ub/2048"), try(73, CacheQ8)})
	if !slices.Equal(best.Settings, []string{"ub/2048"}) {
		t.Errorf("at less than 3 %%, fewer settings win: %q", best.Settings)
	}
}

func TestDropped(t *testing.T) {
	for _, c := range []struct {
		name          string
		p             Priority
		lo, hi        float64
		before, after float64
		want          bool
	}{
		{"measurably worse", Best, -0.183, -0.033, 54, 48, true},
		{"not separated", Balanced, -0.15, 0.05, 54, 51, false},
		{"falls below the threshold", Balanced, -0.05, 0.02, 51, 50, true},
		{"was below already", Balanced, -0.05, 0.02, 50, 49, false},
	} {
		if got := Dropped(c.p, Pair{Lo: c.lo, Hi: c.hi, N: 60}, c.before/60, c.after/60); got != c.want {
			t.Errorf("%s: %v", c.name, got)
		}
	}
}
