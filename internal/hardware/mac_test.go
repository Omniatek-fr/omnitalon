package hardware

import (
	"slices"
	"testing"
)

// The output of a real Mac with 16 GB, from https://apple.stackexchange.com/questions/440459. The active, inactive and
// speculative pages together are the file-backed and anonymous ones: the speculative pages are inside the file-backed ones.
const vmStat = `Mach Virtual Memory Statistics: (page size of 16384 bytes)
Pages free:                                4581.
Pages active:                            173948.
Pages inactive:                          168906.
Pages speculative:                         5133.
Pages throttled:                              0.
Pages wired down:                        119918.
Pages purgeable:                             89.
"Translation faults":                 726424696.
Pages copy-on-write:                    2352123.
Pages zero filled:                     75215138.
Pages reactivated:                    119697667.
Pages purged:                           1363563.
File-backed pages:                        40710.
Anonymous pages:                         307277.
Pages stored in compressor:             4404306.
Pages occupied by compressor:            527236.
Decompressions:                       553185303.
Compressions:                         578504830.
Pageins:                                4814101.
Pageouts:                                135825.
Swapins:                              302428830.
Swapouts:                             314732554.
`

func TestVMAvailable(t *testing.T) {
	got, err := vmAvailable(vmStat)
	if want := uint64(4581+40710+89) * 16384; err != nil || got != want {
		t.Errorf("%d, %v, want %d", got, err, want)
	}
	if _, err := vmAvailable("vm_stat: not found"); err == nil {
		t.Error("an unknown text must not give a memory of 0")
	}
}

// The limits that Metal gave to llama.cpp: 21844 MiB on an M1 Max with 32 GB (issue 22800), 48 GiB on 64 GB.
func TestAppleCard(t *testing.T) {
	for _, c := range []struct{ ram, free, set, total, left int }{
		{8192, 3000, 0, 5461, 3000}, {32768, 30000, 0, 21845, 21845}, {65536, 40000, 0, 49152, 40000}, {16384, 12000, 14000, 14000, 12000}, {16384, -1, -1, 10922, -1},
	} {
		if got := appleCard("Apple M1", c.ram, c.free, c.set); got.TotalMiB != c.total || got.FreeMiB != c.left {
			t.Errorf("%+v: %+v", c, got)
		}
	}
	m := Machine{RAMTotalMiB: 16384, RAMFreeMiB: 9000, Cards: []Card{appleCard("Apple M1", 16384, 9000, 0)}}
	if m.Best() == nil || len(Busy(m)) != 0 {
		t.Errorf("the chip of a Mac computes, and a Mac in normal use is not busy: %+v", Busy(m))
	}
	m.RAMFreeMiB, m.Cards[0].FreeMiB = 3000, 3000
	if b := Busy(m); len(b) != 1 || b[0].Params["used_mib"] != 13384 {
		t.Errorf("a full Mac: %+v", b)
	}
}

// The first text is the example of the manual of sw_vers.
func TestMacName(t *testing.T) {
	for _, c := range []struct {
		in, name     string
		major, minor int
	}{
		{"ProductName:              macOS\nProductVersion:           13.0\nProductVersionExtra:      (a)\nBuildVersion:             22A100\n", "macOS 13.0 (22A100)", 13, 0},
		{"ProductName:\t\tmacOS\nProductVersion:\t\t14.4.1\nBuildVersion:\t\t23E224\n", "macOS 14.4.1 (23E224)", 14, 4},
		{"", "macOS", 0, 0},
	} {
		name := macName(c.in)
		if major, minor, ok := macVersion(name); name != c.name || major != c.major || minor != c.minor || ok != (c.major > 0) {
			t.Errorf("%q, %d.%d %v", name, major, minor, ok)
		}
	}
}

// Invented programs, one per line as `ps -axo pid=,rss=,comm=` writes them.
func TestParsePS(t *testing.T) {
	got := programs(parsePS(`    1  12000 /sbin/launchd
  380 900000 /System/Library/PrivateFrameworks/SkyLight.framework/Resources/WindowServer
  612 204800 /Applications/Google Chrome.app/Contents/MacOS/Google Chrome
  640 307200 /Applications/Google Chrome.app/Contents/Frameworks/Google Chrome Framework.framework/Versions/140/Helpers/Google Chrome Helper (Renderer).app/Contents/MacOS/Google Chrome Helper (Renderer)
  700 614400 /opt/homebrew/bin/ollama
  701 614400 /Applications/Omnitalon.app/Contents/MacOS/omnitalon
  702   2048 -zsh
`))
	if want := []Program{{"ollama", 600}, {"Google Chrome", 500}}; !slices.Equal(got, want) {
		t.Errorf("%+v", got)
	}
}
