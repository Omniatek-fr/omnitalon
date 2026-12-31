package models

import (
	"cmp"
	"slices"
	"strconv"
	"strings"

	"github.com/Omniatek-fr/omnitalon/internal/hardware"
)

// Query is what the user asked for and what the program runs.
type Query struct {
	Need        string // "chat" | "documents" | "code" | "tools" | "reason"
	Lang        string // language of the tests: "fr" | "en"
	Ctx         int    // context to start at, in tokens; the caller always sets it (0 counts the cache as 0)
	KeepVRAMMiB int    // card memory left to other programs
	Build       int    // build of llama.cpp the program runs: an offer that needs a later one is hidden; the caller always sets it (0 hides every offer with a minimum build)
	Max         int    // at most this many choices; 0 for all
}

// Choice is an offer that runs on this PC.
type Choice struct {
	Offer
	Fit    Fit  // "card", "spill" or "ram"
	LangOK bool // the publisher lists the test language, or lists none
}

// pref is a model of a tier with its quantizations, best first. Others of the same model come after.
type pref struct {
	model  string
	quants []string
}

var (
	q4      = []string{"q4_k_m"}
	qwen4   = []string{"ud-iq4_xs", "ud-iq2_s"} // IQ4_XS from 32 GB of memory, IQ2_S from 16 GB
	qwen4XL = []string{"ud-q4_k_xl", "ud-iq4_xs", "ud-iq2_s"}
)

// tiers is the order of preference by tier of PC and need. A tier is the smallest card of its row (on a Mac, what the card may take of the memory); "cpu" is a PC
// without a card, or with a card under 4 GB or an integrated one.
var tiers = map[string]map[string][]pref{
	"cpu": {
		"chat":      {{"gemma4-e4b", nil}, {"lfm3-1.7b", q4}},
		"documents": {{"qwen3.5-4b", q4}, {"lfm3-1.7b", q4}},
		"code":      {{"qwen3.5-4b", q4}, {"minicpm5-15b-a2.5b", nil}},
		"tools":     {{"lfm3-1.7b", q4}, {"nanbeige4.3-3b", q4}},
		"reason":    {{"qwen3.5-4b", q4}, {"nanbeige4.3-3b", q4}},
	},
	"4": {
		"chat":      {{"lfm3-1.7b", q4}, {"qwen3.5-4b", q4}},
		"documents": {{"qwen3.5-4b", q4}, {"lfm3-1.7b", q4}},
		"code":      {{"qwen3.5-4b", q4}, {"nanbeige4.3-3b", q4}},
		"tools":     {{"lfm3-1.7b", q4}, {"nanbeige4.3-3b", q4}},
		"reason":    {{"nanbeige4.3-3b", q4}, {"qwen3.5-4b", q4}},
	},
	"6": {
		"chat":      {{"gemma4-e4b", nil}, {"qwen3.5-4b", q4}},
		"documents": {{"qwen3.5-4b", q4}},
		"code":      {{"nanbeige4.3-3b", q4}, {"qwen3.5-4b", q4}},
		"tools":     {{"nanbeige4.3-3b", q4}, {"lfm3-1.7b", q4}},
		"reason":    {{"nanbeige4.3-3b", q4}, {"qwen3.5-4b", q4}},
	},
	"8": {
		"chat":      {{"qwen3.5-9b", q4}, {"qwen4-35b-a3b", qwen4}},
		"documents": {{"qwen3.5-9b", q4}, {"qwen4-35b-a3b", qwen4}},
		"code":      {{"qwen4-35b-a3b", qwen4}, {"ornith-1.5-9b", q4}},
		"tools":     {{"qwen4-35b-a3b", qwen4}, {"ornith-1.5-9b", q4}},
		"reason":    {{"qwen4-35b-a3b", qwen4}, {"qwen3.5-9b", q4}},
	},
	"12": {
		"chat":      {{"gemma4-12b", nil}, {"qwen4-35b-a3b", qwen4}},
		"documents": {{"qwen4-35b-a3b", qwen4}, {"qwen3.5-9b", []string{"q6_k"}}},
		"code":      {{"qwen4-35b-a3b", qwen4}, {"gemma4-12b", nil}, {"ornith-1.5-9b", []string{"q6_k"}}},
		"tools":     {{"qwen4-35b-a3b", qwen4}, {"minicpm5-15b-a2.5b", nil}},
		"reason":    {{"qwen4-35b-a3b", qwen4}, {"minicpm5-15b-a2.5b", nil}},
	},
	"16": {
		"chat":      {{"qwen4-35b-a3b", qwen4}, {"gemma4-12b", nil}},
		"documents": {{"qwen4-35b-a3b", qwen4}, {"qwen3.8-27b", []string{"ud-q3_k_xl"}}},
		"code":      {{"qwen4-35b-a3b", qwen4}, {"inkling-2-mini", []string{"ud-q3_k_xl"}}, {"muse-glimmer-1.5-30b", []string{"ud-iq3_xxs"}}},
		"tools":     {{"qwen4-35b-a3b", qwen4}, {"inkling-2-mini", []string{"ud-q3_k_xl"}}},
		"reason":    {{"qwen4-35b-a3b", qwen4}, {"qwen3.8-27b", []string{"ud-q3_k_xl"}}},
	},
	"24": {
		"chat":      {{"qwen4-35b-a3b", qwen4XL}, {"qwen3.8-27b", []string{"ud-q4_k_xl"}}},
		"documents": {{"qwen4-35b-a3b", qwen4XL}, {"muse-glimmer-1.5-30b", []string{"ud-q4_k_xl"}}},
		"code":      {{"muse-glimmer-1.5-30b", []string{"ud-q4_k_xl"}}, {"qwen4-35b-a3b", qwen4XL}, {"inkling-2-mini", []string{"ud-q4_k_xl"}}},
		"tools":     {{"muse-glimmer-1.5-30b", []string{"ud-q4_k_xl"}}, {"qwen4-35b-a3b", qwen4XL}},
		"reason":    {{"muse-glimmer-1.5-30b", []string{"ud-q4_k_xl"}}, {"qwen4-35b-a3b", qwen4XL}},
	},
}

var tierSizes = []int{24, 16, 12, 8, 6, 4}

// tierOf names the row of the table for this PC. A card is counted by its size in GB with a margin, as the
// cards report a little less than their size (8 GB: 8188 MiB).
func tierOf(m hardware.Machine) string {
	if c := m.Best(); c != nil && c.TotalMiB > 0 {
		gb := (c.TotalMiB + 384) / 1024
		for _, t := range tierSizes {
			if gb >= t {
				return strconv.Itoa(t)
			}
		}
	}
	return "cpu"
}

// modelKey is what two quantizations of one model share. A file of the user is a model of its own.
func modelKey(o Offer) string {
	if o.Repo == "" {
		return o.ID
	}
	return familyOf(o)
}

func hasLang(o Offer, lang string) bool {
	return lang == "" || len(o.Languages) == 0 || slices.Contains(o.Languages, lang)
}

// Pick returns the offers that run on this PC, best first: the row of the table for its tier and the need, then
// the other models that fit (the smaller ones first without a card, the bigger ones first with one). An offer
// that needs a later build of the engine or does not fit is left out, with the same rule as the start. Of one
// model only one quantization is kept. Models that do not list the test language come after the others.
func Pick(list []Offer, m hardware.Machine, q Query) []Choice {
	_, hasCard := cardMiB(m, q.KeepVRAMMiB)
	byModel := map[string][]Choice{}
	var keys []string
	for _, o := range list {
		if o.MinBuild > q.Build {
			continue
		}
		f := Fits(m, o, q.Ctx, q.KeepVRAMMiB)
		if f.Code != "card" && f.Code != "spill" && f.Code != "ram" {
			continue
		}
		k := modelKey(o)
		if byModel[k] == nil {
			keys = append(keys, k)
		}
		byModel[k] = append(byModel[k], Choice{Offer: o, Fit: f, LangOK: hasLang(o, q.Lang)})
	}
	var out []Choice
	taken := map[string]bool{}
	take := func(k string, quants []string) {
		if taken[k] || len(byModel[k]) == 0 {
			return
		}
		taken[k] = true
		c := byModel[k]
		for _, qn := range quants {
			for _, x := range c {
				if strings.EqualFold(x.Quant, qn) {
					out = append(out, x)
					return
				}
			}
		}
		best := c[0] // the biggest file that fits is the finest quantization; without a card, the smallest one is the only quick one
		for _, x := range c[1:] {
			if hasCard == (x.DownloadBytes() > best.DownloadBytes()) {
				best = x
			}
		}
		out = append(out, best)
	}
	for _, p := range tiers[tierOf(m)][q.Need] {
		take(p.model, p.quants)
	}
	var rest []string
	for _, k := range keys {
		if !taken[k] {
			rest = append(rest, k)
		}
	}
	size := func(k string) int64 {
		n := byModel[k][0].DownloadBytes() // of the file that take would choose
		for _, x := range byModel[k][1:] {
			if hasCard {
				n = max(n, x.DownloadBytes())
			} else {
				n = min(n, x.DownloadBytes())
			}
		}
		return n
	}
	slices.SortStableFunc(rest, func(a, b string) int {
		if hasCard {
			return cmp.Compare(size(b), size(a))
		}
		return cmp.Compare(size(a), size(b))
	})
	for _, k := range rest {
		take(k, nil)
	}
	slices.SortStableFunc(out, func(a, b Choice) int { // stable: false after true
		switch {
		case a.LangOK == b.LangOK:
			return 0
		case a.LangOK:
			return -1
		}
		return 1
	})
	if q.Max > 0 && len(out) > q.Max {
		out = out[:q.Max]
	}
	return out
}
