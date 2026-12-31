package hardware

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

// NoWindow does nothing here: only Windows opens a window for a console program.
func NoWindow(*exec.Cmd) {}

func smiFolders() []string { return nil }

// command runs a short tool of macOS.
func command(path string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	if err != nil {
		err = fmt.Errorf("%s: %w", path, err)
	}
	return string(out), err
}

// sysctl reads a number, -1 when this macOS or this Mac does not have it.
func sysctl(name string) int {
	b, err := unix.SysctlRaw(name)
	switch {
	case err != nil:
	case len(b) == 4:
		return int(int32(binary.LittleEndian.Uint32(b)))
	case len(b) == 8:
		return int(binary.LittleEndian.Uint64(b))
	}
	return -1
}

// AppleChip tells an Apple chip from an Intel one, and whether Rosetta translates this program: it was then built for Intel.
// A program built for Apple chips runs on nothing else.
func AppleChip() (apple, translated bool) {
	translated = sysctl("sysctl.proc_translated") == 1
	return translated || runtime.GOARCH == "arm64", translated
}

func systemCards(_ []Card, _ []process, ramFreeMiB int, all bool, t trace) ([]Card, []process, error) {
	if runtime.GOARCH != "arm64" {
		return nil, nil, nil // no engine can use the card (see engine.CheckMac)
	}
	ram := sysctl("hw.memsize")
	if ram <= 0 {
		err := errors.New("sysctl hw.memsize: no answer")
		t("apple card", "", err)
		return nil, nil, err
	}
	set := sysctl("iogpu.wired_limit_mb")
	card := appleCard(cpuName(), ram>>20, ramFreeMiB, set)
	t("apple card", fmt.Sprintf("%s\nmemory %d bytes, wired limit set %d MiB, limit %d MiB, free %d MiB", card.Name, ram, set, card.TotalMiB, card.FreeMiB), nil)
	if !all {
		return []Card{card}, nil, nil
	}
	model, _ := unix.Sysctl("hw.model")
	t("sysctl", fmt.Sprintf("hw.model %s\nhw.perflevel0.physicalcpu %d\nhw.perflevel1.physicalcpu %d", model, fastCores(), sysctl("hw.perflevel1.physicalcpu")), nil)
	out, err := command("/usr/bin/vm_stat")
	t("vm_stat", out, err)
	out, err = command("/bin/ps", "-axo", "pid=,rss=,comm=")
	procs := parsePS(out)
	text := ""
	for _, p := range programs(procs) {
		text += fmt.Sprintf("%s, %d MiB\n", PublicName(p.Name), p.UsedMiB)
	}
	t("ps", text, err)
	return []Card{card}, procs, nil
}

func ram() (total, free uint64, err error) {
	total, err = unix.SysctlUint64("hw.memsize")
	if err != nil {
		return 0, 0, fmt.Errorf("sysctl hw.memsize: %w", err)
	}
	out, err := command("/usr/bin/vm_stat")
	if err != nil {
		return 0, 0, err
	}
	free, err = vmAvailable(out)
	return total, free, err
}

func diskFree(dir string) (uint64, error) {
	var s unix.Statfs_t
	if err := unix.Statfs(dir, &s); err != nil {
		return 0, fmt.Errorf("statfs: %w", err)
	}
	return s.Bavail * uint64(s.Bsize), nil
}

func cpuName() string {
	s, _ := unix.Sysctl("machdep.cpu.brand_string") // "Apple M2 Pro"
	return strings.TrimSpace(s)
}

func fastCores() int { return max(sysctl("hw.perflevel0.physicalcpu"), 0) }

// osVersion asks sw_vers and not the kernel, which may give an older number to a program built with older tools.
func osVersion() string {
	out, _ := command("/usr/bin/sw_vers")
	return macName(out)
}

// MacOS gives the version of macOS.
func MacOS() (major, minor int, ok bool) { return macVersion(osVersion()) }
