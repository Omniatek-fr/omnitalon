package choice

import (
	"cmp"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
)

// CacheQ8 is the only setting that may change the answers.
const CacheQ8 = "cache/q8"

// Setting is one change to the way a model runs: a stable name "family/value", and the llama-server options.
type Setting struct {
	Name string
	Args []string
}

// Facts is what the choice of the settings to try depends on.
type Facts struct {
	Read      int   // tokens read in the typical exchange
	SizeMiB   int   // weights
	Blocks    int   // of the model, 0 unknown
	MTP       bool  // the file holds a head that predicts several tokens
	Card      bool  // a card computes
	Spills    bool  // a model with experts that does not fit on the cards
	FreeMiB   int   // on the cards before the start, after the reserve; -1 unknown
	OneCard   []int // cards that can hold the whole model alone, when the PC has several
	Threads   int
	FastCores int  // performance cores of an Apple chip: the engine takes them all by itself; 0 elsewhere
	KeepCache bool // the cache must not be compressed: it is already, or the quality cannot be measured again
}

func Q8() Setting { return Setting{CacheQ8, []string{"-ctk", "q8_0", "-ctv", "q8_0"}} }

// NeedMiB is an estimate of the memory a model takes beside its context.
func NeedMiB(sizeMiB int) int { return sizeMiB*11/10 + 1536 }

// Round1 lists the settings to try one at a time.
func Round1(f Facts) []Setting {
	var out []Setting
	add := func(name string, args ...string) { out = append(out, Setting{name, args}) }
	if f.Read > 512 { // the default batch reads a shorter text in one go
		add("ub/1024", "-ub", "1024")
		add("ub/2048", "-ub", "2048")
	}
	add("spec/ngram", "--spec-type", "ngram-mod")
	if f.MTP {
		add("spec/mtp", "--spec-type", "draft-mtp")
	}
	if len(f.OneCard) > 0 && !f.Spills {
		for _, i := range f.OneCard {
			add("placement/gpu"+strconv.Itoa(i), "-sm", "none", "-mg", strconv.Itoa(i))
		}
	}
	if f.Card && f.Spills {
		if !f.KeepCache {
			out = append(out, Q8())
		}
		for _, n := range expertLayers(f) {
			add("experts/"+strconv.Itoa(n), "-ncmoe", strconv.Itoa(n))
		}
		add("experts/all", "-cmoe")
	}
	if (!f.Card || f.Spills) && f.Threads > 1 {
		counts := []int{f.Threads / 2, f.Threads}
		if f.FastCores > 0 {
			counts = slices.DeleteFunc(counts[1:], func(n int) bool { return n == f.FastCores })
		}
		for _, n := range counts {
			add("threads/"+strconv.Itoa(n), "-t", strconv.Itoa(n))
		}
	}
	return out
}

// expertLayers computes how many layers must leave their experts in memory for the rest to fit on the cards, then a few more.
// All of them is another setting.
func expertLayers(f Facts) []int {
	if f.Blocks <= 0 || f.FreeMiB < 0 || f.SizeMiB <= 0 {
		return nil
	}
	size, blocks := float64(f.SizeMiB)*1.1, float64(f.Blocks)
	first := int(math.Ceil(blocks * (size + 1536 - float64(f.FreeMiB)) / size))
	if first <= 0 {
		return nil
	}
	second := first + (f.Blocks+7)/8
	return slices.DeleteFunc([]int{first, second}, func(n int) bool { return n >= f.Blocks })
}

// Try is a group of settings, once measured. No setting: the start.
type Try struct {
	Settings []string
	Time     time.Duration
}

// Gains tells whether a time is shorter than the one of the start by enough to count.
func Gains(start, t time.Duration) bool { return float64(t)*MinGain < float64(start) }

func family(setting string) string {
	name, _, _ := strings.Cut(setting, "/")
	return name
}

// Round2 lists what to measure after the first round, the start again first: the best settings of each family together, the best
// one alone, and the first group without the compressed cache. Nil when no setting gains anything.
func Round2(start time.Duration, tries []Try) [][]string {
	good := slices.DeleteFunc(slices.Clone(tries), func(t Try) bool { return !Gains(start, t.Time) })
	if len(good) == 0 {
		return nil
	}
	slices.SortStableFunc(good, func(a, b Try) int { return cmp.Compare(a.Time, b.Time) })
	seen := map[string]bool{}
	var all, safe []string
	for _, t := range good {
		name := t.Settings[0]
		if seen[family(name)] {
			continue
		}
		seen[family(name)] = true
		all = append(all, name)
		if name != CacheQ8 {
			safe = append(safe, name)
		}
	}
	out := [][]string{{}}
	for _, group := range [][]string{all, all[:1], safe} {
		if len(group) > 0 && !slices.ContainsFunc(out, func(o []string) bool { return slices.Equal(o, group) }) {
			out = append(out, group)
		}
	}
	return out
}

// Keep picks among the tries of the second round. start is the time of the start, measured again. gain is 0.14 for 14 % more
// exchanges in the same time. ok is false when the start is the best.
func Keep(start time.Duration, tries []Try) (best Try, gain float64, ok bool) {
	good := slices.DeleteFunc(slices.Clone(tries), func(t Try) bool { return !Gains(start, t.Time) })
	if len(good) == 0 {
		return Try{}, 0, false
	}
	shortest := slices.MinFunc(good, func(a, b Try) int { return cmp.Compare(a.Time, b.Time) }).Time
	good = slices.DeleteFunc(good, func(t Try) bool { return Gains(t.Time, shortest) })
	best = slices.MinFunc(good, func(a, b Try) int {
		return cmp.Or(cmp.Compare(len(a.Settings), len(b.Settings)), cmp.Compare(a.Time, b.Time))
	})
	return best, float64(start)/float64(best.Time) - 1, true
}
