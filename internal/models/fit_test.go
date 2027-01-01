package models

import (
	"testing"

	"github.com/Omniatek-fr/omnitalon/internal/hardware"
)

func offerByID(t *testing.T, id string) Offer {
	t.Helper()
	list, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range list {
		if o.ID == id {
			return o
		}
	}
	t.Fatalf("no offer %s", id)
	return Offer{}
}

// machine: a PC with one dedicated card (free memory freeMiB), ramMiB of memory, plenty of disk.
func machine(cardMiB, freeMiB, ramMiB int) hardware.Machine {
	m := hardware.Machine{RAMTotalMiB: ramMiB, RAMFreeMiB: ramMiB, DiskFreeMiB: 1 << 22, Monitored: true}
	if cardMiB > 0 {
		m.Cards = []hardware.Card{{Name: "card", Kind: hardware.Dedicated, TotalMiB: cardMiB, FreeMiB: freeMiB}}
	}
	return m
}

// mac: a Mac with ramMiB of memory, of which its card may take limitMiB.
func mac(limitMiB, ramMiB, freeMiB int) hardware.Machine {
	return hardware.Machine{OS: "darwin", RAMTotalMiB: ramMiB, RAMFreeMiB: freeMiB, DiskFreeMiB: 1 << 22, Monitored: true,
		Cards: []hardware.Card{{Name: "Apple M2", Kind: hardware.Unified, TotalMiB: limitMiB, FreeMiB: min(limitMiB, freeMiB)}}}
}

func TestFits(t *testing.T) {
	nine := offerByID(t, "qwen3.5-9b/q4_k_m") // dense, 5.7 GB
	q4 := offerByID(t, "qwen4-35b-a3b/ud-iq2_s")
	q4big := offerByID(t, "qwen4-35b-a3b/ud-iq4_xs")
	for _, c := range []struct {
		name string
		m    hardware.Machine
		o    Offer
		ctx  int
		keep int
		want string
	}{
		{"dense on 8 GiB free", machine(8192, 8192, 16384), nine, 8192, 0, "card"},
		{"dense on 6 GiB free", machine(6144, 6144, 65536), nine, 8192, 0, "no"}, // a dense model never leaves the card
		{"dense, card kept for others", machine(8192, 8192, 16384), nine, 8192, 2048, "no"},
		{"dense without a card", machine(0, 0, 16384), nine, 8192, 0, "ram"},
		{"dense without enough memory", machine(0, 0, 8192), nine, 8192, 0, "no"},
		{"integrated card counts as none", hardware.Machine{RAMTotalMiB: 16384, DiskFreeMiB: 1 << 22,
			Cards: []hardware.Card{{Kind: hardware.Shared, TotalMiB: 4096, FreeMiB: 4096}}}, nine, 8192, 0, "ram"},
		{"experts, 8 GB card, 32 GB memory", machine(8188, 7500, 32768), q4, 8192, 0, "spill"},
		{"experts IQ2_S, 8 GB card, 16 GB memory", machine(8188, 7500, 16384), q4, 8192, 0, "spill"},
		{"experts IQ4_XS, 8 GB card, 16 GB memory", machine(8188, 7500, 16384), q4big, 8192, 0, "no"},
		{"experts IQ4_XS, 8 GB card, 32 GB memory", machine(8188, 7500, 32768), q4big, 8192, 0, "spill"},
		{"experts, card too small for the rest", machine(2048, 2048, 65536), q4, 8192, 0, "no"},
		{"experts without a card", machine(0, 0, 32768), q4, 8192, 0, "ram"},
		{"experts on a big card", machine(24576, 24000, 8192), q4, 8192, 0, "card"},
		// A Mac: nothing spills, and the free memory counts once.
		{"Mac, dense", mac(10922, 16384, 11000), nine, 8192, 2048, "card"},
		{"Mac, memory taken by the open programs", mac(10922, 16384, 7000), nine, 8192, 2048, "no"},
		{"Mac, experts bigger than the limit", mac(10922, 16384, 15000), q4big, 8192, 2048, "no"},
		{"Mac, experts inside the limit", mac(24576, 36864, 30000), q4big, 8192, 2048, "card"},
		{"Mac, free memory unknown", mac(10922, 16384, -1), nine, 8192, 2048, "card"},
		// Unreadable values are -1: the free memory of the card is its total less 1 GiB, memory unknown is none.
		{"card free unknown", machine(8192, -1, 16384), nine, 8192, 0, "card"},
		{"card free unknown, tight", machine(6144, -1, 16384), nine, 8192, 0, "no"},
		{"memory unknown, no card", machine(0, 0, -1), nine, 8192, 0, "no"},
		{"memory unknown, card fits", machine(8192, 8192, -1), nine, 8192, 0, "card"},
	} {
		if got := Fits(c.m, c.o, c.ctx, c.keep); got.Code != c.want {
			t.Errorf("%s: %+v, want %s", c.name, got, c.want)
		}
	}
	// The part of the list read from the disk does not count for the memory: 11.5 GB more would not fit 20 GB.
	if f := Fits(machine(0, 0, 20480), q4, 8192, 0); f.Code != "ram" || f.NeedMiB > 16384 {
		t.Errorf("table on the disk counted for memory: %+v", f)
	}
}

func TestFitsDisk(t *testing.T) {
	q4 := offerByID(t, "qwen4-35b-a3b/ud-iq2_s") // 25.5 GB to fetch
	m := machine(24576, 24000, 32768)
	m.DiskFreeMiB = 25000
	if f := Fits(m, q4, 8192, 0); f.Code != "disk" || f.NeedMiB < 24000+5000 {
		t.Errorf("disk: %+v", f)
	}
	m.DiskFreeMiB = 30000
	if f := Fits(m, q4, 8192, 0); f.Code != "card" {
		t.Errorf("room for the download: %+v", f)
	}
	m.DiskFreeMiB = -1 // unknown: not a reason to refuse
	if f := Fits(m, q4, 8192, 0); f.Code != "card" {
		t.Errorf("disk unknown: %+v", f)
	}
	m.DiskFreeMiB = 0
	file := Offer{ID: "user/x", Files: []File{{Path: "/x.gguf", Size: 1 << 30, Role: "weights"}}}
	if f := Fits(m, file, 8192, 0); f.Code == "disk" {
		t.Errorf("a file of the user needs no download: %+v", f)
	}
}

// Published figures: the cache of the dearest model and the memory of two cards at 32k.
func TestFitsAgainstPublishedFigures(t *testing.T) {
	m := machine(24576, 24576, 65536)
	for _, c := range []struct {
		id        string
		published int // MiB, llama.cpp b10988, f16 cache, 32768 tokens
	}{{"gemma4-12b/q4_0", 8088}, {"qwen3.5-9b/q6_k", 7804}, {"ornith-1.5-9b/q6_k", 7710}} {
		need := Fits(m, offerByID(t, c.id), 32768, 0).NeedMiB
		// Ours is higher (weights * 1.1 is a margin) and never by more than 20 %.
		if need < c.published || float64(need) > float64(c.published)*1.2 {
			t.Errorf("%s: %d MiB, published %d", c.id, need, c.published)
		}
	}
}

func TestFitsMiB(t *testing.T) {
	mib, where := FitsMiB(machine(8188, 7500, 16384), 8192, 0)
	if where != "card" || mib < 5500 || mib > 7500 {
		t.Errorf("card: %d %s", mib, where)
	}
	if mib, where := FitsMiB(machine(0, 0, 16384), 8192, 0); where != "ram" || mib < 9000 || mib > 12288 {
		t.Errorf("ram: %d %s", mib, where)
	}
	if mib, _ := FitsMiB(machine(0, 0, -1), 8192, 0); mib != -1 {
		t.Errorf("unknown memory: %d", mib)
	}
	// Every dense offer of the list at or under the size fits the card.
	list, _ := Load()
	for _, free := range []int{4096, 6144, 8192, 12288, 16384, 24576} {
		m := machine(free, free, 32768)
		limit, _ := FitsMiB(m, 8192, 0)
		for _, o := range list {
			if !o.Experts && int64(o.WeightsMiB()) <= int64(limit) {
				if f := Fits(m, o, 8192, 0); f.Code != "card" {
					t.Errorf("%d MiB card: %s weighs %d MiB (limit %d) and gets %+v", free, o.ID, o.WeightsMiB(), limit, f)
				}
			}
		}
	}
}

func TestEveryOfferHasItsShape(t *testing.T) {
	list, _ := Load()
	for _, o := range list {
		f, ok := families[familyOf(o)]
		if !ok || f.Shape.Global+f.Shape.Window == 0 {
			t.Errorf("%s has no shape", o.ID)
		}
		if o.Experts != (f.NonExpert < 1) {
			t.Errorf("%s: experts %v and share outside the experts %v disagree", o.ID, o.Experts, f.NonExpert)
		}
	}
}

// Memory already in use counts: a PC with little free memory is not offered what the start would refuse.
func TestRAMFollowsFreeMemory(t *testing.T) {
	m := hardware.Machine{RAMTotalMiB: 16384, RAMFreeMiB: 6144}
	if got := ramMiB(m, 0); got != 2048 {
		t.Errorf("free 6 GiB of 16: %d", got)
	}
	m.RAMFreeMiB = 14000
	if got := ramMiB(m, 0); got != 9904 {
		t.Errorf("free 14000 of 16384: %d", got)
	}
	m.RAMFreeMiB = -1
	if got := ramMiB(m, 0); got != 12288 {
		t.Errorf("free unknown: %d", got)
	}
}
