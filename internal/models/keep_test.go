package models

import (
	"testing"

	"github.com/Omniatek-fr/omnitalon/internal/hardware"
)

// What a shared PC leaves to the other programs, in GiB.
func TestKeepMiB(t *testing.T) {
	apple := func(gib int) hardware.Machine { return mac(gib<<10*2/3, gib<<10, gib<<10/2) }
	for _, c := range []struct {
		name                         string
		m                            hardware.Machine
		aloneMiB                     int
		least, advised, most, given2 int
	}{
		{"Mac 8 GB", apple(8), 2048, 2, 2, 4, 2},
		{"Mac 16 GB", apple(16), 2048, 2, 2, 8, 2},
		{"Mac 24 GB", apple(24), 2048, 2, 3, 12, 2},
		{"Mac 32 GB", apple(32), 2048, 2, 4, 16, 2},
		{"Mac 36 GB", apple(36), 2048, 2, 4, 18, 2},
		{"Mac 48 GB", apple(48), 2048, 2, 6, 24, 2},
		{"Mac 64 GB", apple(64), 2048, 2, 8, 32, 2},
		{"Mac 128 GB", apple(128), 2048, 2, 16, 64, 2},
		{"Mac 64 GB, processor alone", hardware.Machine{OS: "darwin", RAMTotalMiB: 64 << 10}, 4096, 2, 8, 32, 2},
		{"card 8 GB", machine(8188, 7500, 32768), 1024, 2, 2, 4, 2},
		{"card 24 GB", machine(24564, 24000, 65536), 1024, 2, 2, 12, 2},
		{"no card, 8 GB", machine(0, 0, 7900), 1975, 2, 2, 4, 2}, // a PC reports a little less than its size
		{"no card, 16 GB", machine(0, 0, 16124), 4031, 4, 4, 8, 4},
		{"no card, 32 GB", machine(0, 0, 32688), 4096, 4, 8, 16, 4},
		{"nothing could be read", machine(0, 0, -1), 0, 2, 2, 2, 2},
	} {
		if got := KeepMiB(c.m, false, 9999); got != c.aloneMiB {
			t.Errorf("%s, not shared: %d, want %d", c.name, got, c.aloneMiB)
		}
		for asked, want := range map[int]int{0: c.advised, 1: c.least, 2048: c.given2, 1 << 30: c.most} {
			if got := KeepMiB(c.m, true, asked); got != want<<10 {
				t.Errorf("%s, asked %d: %d, want %d GiB", c.name, asked, got, want)
			}
		}
	}
}

// A Mac has two bounds: the limit of its card less 1 GiB, and the available memory less the amount. The target of the engine,
// which sees the limit only, leaves the model the same room.
func TestRoomOfAMac(t *testing.T) {
	for _, c := range []struct {
		name                   string
		limit, ram, free, keep int
		room                   int
	}{
		{"the limit is the lower one: the amount is not taken from it", 21845, 32768, 30000, 4096, 20821},
		{"the other programs hold much", 21845, 32768, 16000, 4096, 11904},
		{"nothing is left", 21845, 32768, 3000, 4096, 0},
		{"what is available is unknown", 49152, 65536, -1, 16384, 45056},
	} {
		m := mac(c.limit, c.ram, c.free)
		if room, _ := cardMiB(m, c.keep); room != c.room {
			t.Errorf("%s: %d, want %d", c.name, room, c.room)
		}
		if got := FitTarget(m, c.keep); got != c.limit-c.room {
			t.Errorf("%s: target %d, want %d", c.name, got, c.limit-c.room)
		}
	}
	if got := FitTarget(machine(8188, 7500, 32768), 3072); got != 3072 {
		t.Errorf("a dedicated card reports its free memory: target %d", got)
	}
}

// Without a card, the amount is the whole of what is kept, and not more than what the PC keeps in any case.
func TestRAMKeepsTheAmount(t *testing.T) {
	m := machine(0, 0, 32768)
	m.RAMFreeMiB = 20000
	for keep, want := range map[int]int{0: 15904, 4096: 15904, 8192: 11808} {
		if got := ramMiB(m, keep); got != want {
			t.Errorf("%d MiB kept: %d, want %d", keep, got, want)
		}
	}
}
