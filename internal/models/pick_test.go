package models

import (
	"testing"

	"github.com/Omniatek-fr/omnitalon/internal/hardware"
)

func ids(cs []Choice) []string {
	out := make([]string, len(cs))
	for i, c := range cs {
		out[i] = c.ID
	}
	return out
}

func pick(t *testing.T, m hardware.Machine, q Query) []Choice {
	t.Helper()
	list, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if q.Ctx == 0 {
		q.Ctx = 8192
	}
	if q.Build == 0 {
		q.Build = 13368
	}
	return Pick(list, m, q)
}

func TestPickByTierAndNeed(t *testing.T) {
	for _, c := range []struct {
		name  string
		m     hardware.Machine
		q     Query
		first []string // the beginning of the answer
	}{
		{"8 GB card, 32 GB memory, code", machine(8188, 7600, 32768), Query{Need: "code", Lang: "fr"},
			[]string{"qwen4-35b-a3b/ud-iq4_xs", "ornith-1.5-9b/q4_k_m"}},
		{"8 GB card, 16 GB memory: the lighter Qwen4", machine(8188, 7600, 16384), Query{Need: "code", Lang: "fr"},
			[]string{"qwen4-35b-a3b/ud-iq2_s", "ornith-1.5-9b/q4_k_m"}},
		{"8 GB card, 8 GB memory: Qwen4 does not fit", machine(8188, 7600, 8192), Query{Need: "chat", Lang: "fr"},
			[]string{"qwen3.5-9b/q4_k_m"}},
		{"12 GB card, chat", machine(12282, 11800, 32768), Query{Need: "chat", Lang: "en"},
			[]string{"gemma4-12b/q4_0", "qwen4-35b-a3b/ud-iq4_xs"}},
		{"24 GB card, 64 GB memory, tools", machine(24564, 24000, 65536), Query{Need: "tools", Lang: "en", Build: 13691},
			[]string{"muse-glimmer-1.5-30b/ud-q4_k_xl", "qwen4-35b-a3b/ud-q4_k_xl"}},
		{"24 GB card, an engine without Muse", machine(24564, 24000, 65536), Query{Need: "tools", Lang: "en"},
			[]string{"qwen4-35b-a3b/ud-q4_k_xl"}},
		{"no card, 16 GB memory, chat", machine(0, 0, 16384), Query{Need: "chat", Lang: "fr"},
			[]string{"gemma4-e4b/ud-q4_k_xl", "lfm3-1.7b/q4_k_m"}},
		{"integrated card counts as none", hardware.Machine{RAMTotalMiB: 16384, DiskFreeMiB: 1 << 22,
			Cards: []hardware.Card{{Kind: hardware.Shared, TotalMiB: 8192, FreeMiB: 8192}}}, Query{Need: "documents", Lang: "fr"},
			[]string{"qwen3.5-4b/q4_k_m", "lfm3-1.7b/q4_k_m"}},
		{"4 GB card, reasoning", machine(4096, 3900, 16384), Query{Need: "reason", Lang: "en"},
			[]string{"nanbeige4.3-3b/q4_k_m", "qwen3.5-4b/q4_k_m"}},
	} {
		got := ids(pick(t, c.m, c.q))
		if len(got) < len(c.first) {
			t.Errorf("%s: %v", c.name, got)
			continue
		}
		for i, want := range c.first {
			if got[i] != want {
				t.Errorf("%s: %v, want it to start with %v", c.name, got, c.first)
				break
			}
		}
	}
}

func TestPickRules(t *testing.T) {
	m := machine(24564, 24000, 65536)
	all := pick(t, m, Query{Need: "code", Lang: "en", Build: 13691})
	seen := map[string]bool{}
	for _, c := range all {
		if f := familyOf(c.Offer); seen[f] {
			t.Errorf("two quantizations of %s", f)
		} else {
			seen[f] = true
		}
		if c.Fit.Code != "card" && c.Fit.Code != "spill" && c.Fit.Code != "ram" {
			t.Errorf("%s: fit %q is not one the plan takes", c.ID, c.Fit.Code)
		}
	}
	if len(all) != 12 {
		t.Errorf("a 24 GB card with 64 GB runs the 12 models, got %d: %v", len(all), ids(all))
	}
	if n := len(pick(t, m, Query{Need: "code", Lang: "en", Build: 13691, Max: 3})); n != 3 {
		t.Errorf("Max 3 gave %d", n)
	}
	if got := ids(pick(t, m, Query{Need: "code", Lang: "en", Build: 13368})); len(got) != 11 {
		t.Errorf("without Muse: %v", got)
	}
	// A card kept for others, a disk too small: what does not fit is left out.
	small := machine(8188, 7600, 16384)
	small.DiskFreeMiB = 9000
	for _, c := range pick(t, small, Query{Need: "chat", Lang: "en", KeepVRAMMiB: 2048}) {
		if c.DownloadBytes()>>20+DiskReserveMiB > 9000 {
			t.Errorf("%s needs more disk than there is", c.ID)
		}
		if c.Fit.Code == "card" && Fits(small, c.Offer, 8192, 2048).Code != "card" {
			t.Errorf("%s: pick and fits disagree", c.ID)
		}
	}
}

// Models whose card lists no French come after the others; an empty list says nothing.
func TestPickLanguage(t *testing.T) {
	m := machine(6144, 5800, 16384)
	fr := pick(t, m, Query{Need: "reason", Lang: "fr"})
	if ids(fr)[0] != "qwen3.5-4b/q4_k_m" {
		t.Errorf("french: %v", ids(fr))
	}
	var seenBad bool
	for _, c := range fr {
		if !c.LangOK {
			seenBad = true
		} else if seenBad {
			t.Errorf("%s (french) comes after a model without french: %v", c.ID, ids(fr))
		}
	}
	if en := pick(t, m, Query{Need: "reason", Lang: "en"}); ids(en)[0] != "nanbeige4.3-3b/q4_k_m" || !en[0].LangOK {
		t.Errorf("english: %v", ids(en))
	}
	for _, c := range fr {
		if c.ID == "nanbeige4.3-3b/q4_k_m" && c.LangOK {
			t.Error("nanbeige lists en and zh only")
		}
		if c.ID == "gemma4-e4b/ud-q4_k_xl" && !c.LangOK {
			t.Error("a card that lists no language is not demoted")
		}
	}
}

// Without a card the small ones come first after the table; with one, the big ones.
func TestPickOrderOfTheRest(t *testing.T) {
	size := func(cs []Choice) []int64 {
		var s []int64
		for _, c := range cs {
			s = append(s, c.DownloadBytes())
		}
		return s
	}
	cpu := pick(t, machine(0, 0, 65536), Query{Need: "chat", Lang: "en"})
	s := size(cpu)
	for i := 3; i < len(s); i++ { // the first two are the table's, the rest ascends
		if s[i] < s[i-1] {
			t.Errorf("no card: %v is not ascending after the table", ids(cpu))
			break
		}
	}
	card := pick(t, machine(24564, 24000, 65536), Query{Need: "chat", Lang: "en"})
	s = size(card)
	for i := 3; i < len(s); i++ {
		if s[i] > s[i-1] {
			t.Errorf("with a card: %v is not descending after the table", ids(card))
			break
		}
	}
}

func TestPickKeepsEachFileOfTheUser(t *testing.T) {
	list, _ := Load()
	mine := func(name string, size int64) Offer {
		return Offer{ID: "user/" + name, Name: name, Files: []File{{Path: "/m/" + name + ".gguf", Size: size, Role: "weights"}}, Thinking: "none"}
	}
	got := Pick(append(list, mine("a", 1<<30), mine("b", 2<<30)), machine(8188, 7600, 16384), Query{Need: "chat", Lang: "fr", Ctx: 8192, Build: 13368})
	n := 0
	for _, c := range got {
		if c.ID == "user/a" || c.ID == "user/b" {
			n++
			if !c.LangOK {
				t.Errorf("%s: a file of the user lists no language and is not demoted", c.ID)
			}
		}
	}
	if n != 2 {
		t.Errorf("%d of the 2 files of the user: %v", n, ids(got))
	}
}
