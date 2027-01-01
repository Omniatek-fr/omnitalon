package hardware

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/Omniatek-fr/omnitalon/internal/fault"
)

// trace receives what each source said, as it said it, for `omnitalon diag`. The names of the user's programs are not in it.
type trace func(source, text string, err error)

func silent(string, string, error) {}

// Read reads the whole PC. dir is the folder of the models; it may not exist yet.
func Read(ctx context.Context, dir string) Machine { return Diagnose(ctx, dir, silent) }

// Diagnose is Read, and gives each raw reading to out. It keeps back the names of the programs it does not know.
func Diagnose(ctx context.Context, dir string, out func(source, text string, err error)) Machine {
	m := read(ctx, true, out)
	m.OSVersion, m.CPU, m.FastCores, m.DiskFreeMiB = osVersion(), cpuName(), fastCores(), -1
	folder := existing(dir)
	free, err := room(dir)
	if err == nil {
		m.DiskFreeMiB = int(free >> 20)
	}
	out("disk", fmt.Sprintf("folder %s\nfree %d bytes", folder, free), err)
	out("system", fmt.Sprintf("%s\n%s\n%d threads", m.OSVersion, m.CPU, m.Threads), nil)
	return m
}

// ErrUnplugged: the disk of a folder is not there, an external one most of the time.
var ErrUnplugged = errors.New("the disk is not there")

// DiskFreeMiB is the free room of the disk of a folder, which may not exist yet.
func DiskFreeMiB(dir string) (int, error) {
	free, err := room(dir)
	if err != nil {
		return -1, err
	}
	return int(free >> 20), nil
}

// room looks first for the disk itself. Without it, the nearest folder that is there is on another disk.
func room(dir string) (uint64, error) {
	if point := mountPoint(runtime.GOOS, os.Getenv("USER"), dir); point != "" {
		if _, err := os.Stat(point); err != nil {
			return 0, ErrUnplugged
		}
	}
	return diskFree(existing(dir))
}

// mountPoint is the folder that comes and goes with the disk of dir, or nothing on a disk that is always there.
func mountPoint(goos, user, dir string) string {
	var parents []string
	switch goos {
	case "windows":
		if volume := filepath.VolumeName(dir); volume != "" {
			return volume + `\`
		}
	case "darwin":
		parents = []string{"/Volumes/"}
	default:
		if user != "" {
			parents = []string{"/run/media/" + user + "/", "/media/" + user + "/"}
		}
		parents = append(parents, "/media/")
	}
	for _, parent := range parents {
		if rest, ok := strings.CutPrefix(dir, parent); ok && rest != "" {
			name, _, _ := strings.Cut(rest, "/")
			return parent + name
		}
	}
	return ""
}

const sampleEvery = 2 * time.Second

var last struct {
	sync.Mutex
	at time.Time
	m  Machine
}

// Sample reads what moves: the memory, and the memory, load and temperature of the cards. It leaves the disk, the
// processor, the CUDA version and the programs out. Called more often than every 2 s, it returns the last reading.
func Sample(ctx context.Context) Machine {
	last.Lock()
	defer last.Unlock()
	if last.at.IsZero() || time.Since(last.at) >= sampleEvery {
		m := read(ctx, false, silent)
		if ctx.Err() != nil {
			return m // cut short: not worth keeping
		}
		last.m, last.at = m, time.Now()
	}
	m := last.m
	m.Cards = append([]Card{}, m.Cards...) // the caller may change its own
	return m
}

func read(ctx context.Context, all bool, t trace) Machine {
	m := Machine{OS: runtime.GOOS, Threads: runtime.NumCPU(), RAMTotalMiB: -1, RAMFreeMiB: -1, DiskFreeMiB: -1, Programs: []Program{}}
	total, free, err := ram()
	if err == nil {
		m.RAMTotalMiB, m.RAMFreeMiB = int(total>>20), int(free>>20)
	}
	t("memory", fmt.Sprintf("total %d bytes\nfree %d bytes", total, free), err)
	nvidia, driver := smiCards(ctx, t)
	m.Driver = driver
	var apps []process
	if all && len(nvidia) > 0 {
		m.CUDA, apps = smiCUDA(ctx, t), smiApps(ctx, t)
	}
	cards, procs, err := systemCards(nvidia, apps, m.RAMFreeMiB, all, t)
	m.Cards = append([]Card{}, cards...)
	m.CardsUnread = err != nil && len(cards) == 0
	m.Programs = programs(procs)
	m.Monitored = true
	for _, c := range m.Cards {
		if c.Usable() && c.FreeMiB < 0 {
			m.Monitored = false
		}
	}
	return m
}

// existing returns dir, or its nearest parent that exists.
func existing(dir string) string {
	for dir != "" {
		if _, err := os.Stat(dir); err == nil {
			return dir
		}
		up := filepath.Dir(dir)
		if up == dir {
			break
		}
		dir = up
	}
	return dir
}

// A desktop keeps its cards a little busy: windows, a browser, a video.
const (
	busyUtilPct   = 50
	busyMinMiB    = 1536 // taken before the test, or a quarter of the card when that is more
	busyServerMiB = 512  // a model server holding this much still has a model loaded
)

// Busy says what would spoil a measure on the cards of m: card.busy (card, used_mib, util_pct, programs: names, model
// servers first), card.unmonitored (card) and card.unread. used_mib and util_pct are -1 when unknown. Nothing is ever stopped.
func Busy(m Machine) []fault.Fault {
	out := []fault.Fault{}
	if m.CardsUnread {
		out = append(out, *fault.New("card.unread", nil))
	}
	names, server := []string{}, false
	for _, p := range m.Programs {
		names = append(names, p.Name)
		server = server || isServer(p.Name) && p.UsedMiB >= busyServerMiB
	}
	busy := func(c Card) {
		held, _ := m.Held(c)
		out = append(out, *fault.New("card.busy", nil, "card", c.Name, "used_mib", held, "util_pct", c.UtilPct, "programs", names))
	}
	seen := false
	for _, c := range m.Cards {
		most := max(busyMinMiB, c.TotalMiB/4)
		if c.Kind == Unified {
			most = c.TotalMiB / 2 // macOS and the open programs always hold a part of it
		}
		switch {
		case !c.Usable():
		case c.FreeMiB < 0:
			out = append(out, *fault.New("card.unmonitored", nil, "card", c.Name))
		case used(c) > most || c.UtilPct >= busyUtilPct:
			busy(c)
			seen = true
		}
	}
	if best := m.Best(); server && !seen && best != nil {
		busy(*best)
	}
	return out
}

func used(c Card) int {
	if c.TotalMiB < 0 || c.FreeMiB < 0 {
		return -1
	}
	return max(c.TotalMiB-c.FreeMiB, 0)
}

// PCI vendors.
const (
	pciNVIDIA = 0x10de
	pciAMD    = 0x1002
	pciIntel  = 0x8086
)

// vendorOf names the maker of a card. ok is false for an adapter that computes nothing: those of virtual machines, of
// remote desktops and of server boards.
func vendorOf(id uint32) (name string, ok bool) {
	switch id {
	case pciNVIDIA:
		return "nvidia", true
	case pciAMD:
		return "amd", true
	case pciIntel:
		return "intel", true
	case 0x1414, 0x15ad, 0x80ee, 0x1af4, 0x1b36, 0x1234, 0x1ab8, 0x5853, 0x1013, // Microsoft, VMware, VirtualBox, virtio, QXL, Bochs, Parallels, Xen, Cirrus
		0x102b, 0x1a03: // Matrox, ASPEED
		return "", false
	}
	return "other", true
}

// sharedMemory is the memory of an integrated card: a part set aside at the start of the PC, and a part of the memory of the
// PC, which other programs use too. Values in bytes, ramFree in MiB.
func sharedMemory(ownTotal, ownUsed, pcTotal, pcUsed uint64, ramFreeMiB int) (totalMiB, freeMiB int) {
	totalMiB = int((ownTotal + pcTotal) >> 20)
	if ramFreeMiB < 0 {
		return totalMiB, -1
	}
	return totalMiB, minus(ownTotal, ownUsed) + min(minus(pcTotal, pcUsed), ramFreeMiB)
}

// minus is total-used in MiB, never below 0.
func minus(total, used uint64) int {
	if used >= total {
		return 0
	}
	return int((total - used) >> 20)
}

// RAMFreeMiB is the free memory of the PC now, -1 when it cannot be read. It is one call of the system, or one short
// command on a Mac: it may be asked every second.
func RAMFreeMiB() int {
	_, free, err := ram()
	if err != nil {
		return -1
	}
	return int(free >> 20)
}

// Cards reads the cards now, whatever the age of the last Sample: the memory that a model has just taken must be seen.
func Cards(ctx context.Context) []Card { return read(ctx, false, silent).Cards }
