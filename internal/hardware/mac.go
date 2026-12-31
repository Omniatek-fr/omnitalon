package hardware

import (
	"cmp"
	"errors"
	"fmt"
	"path"
	"regexp"
	"strconv"
	"strings"
)

// This file reads what the commands of macOS write (sys_darwin.go). It holds no call, so it is tested on every system.

// macLimitMiB is what macOS lets the card take of the memory: the limit that the user set (iogpu.wired_limit_mb, 0 when he
// did not), otherwise the default of macOS, which Metal gives as recommendedMaxWorkingSetSize.
func macLimitMiB(ramMiB, setMiB int) int {
	switch {
	case setMiB > 0:
		return min(setMiB, ramMiB)
	case ramMiB <= 36<<10:
		return ramMiB * 2 / 3
	}
	return ramMiB * 3 / 4
}

func appleCard(chip string, ramMiB, ramFreeMiB, setMiB int) Card {
	limit := macLimitMiB(ramMiB, setMiB)
	return Card{ID: "apple", Name: cmp.Or(chip, "Apple"), Vendor: "apple", Kind: Unified, Source: "sysctl+vm_stat",
		TotalMiB: limit, FreeMiB: min(limit, ramFreeMiB), UtilPct: -1, TempC: -1} // -1 stays the smallest
}

var (
	vmPageSize = regexp.MustCompile(`page size of (\d+) bytes`)
	vmPages    = regexp.MustCompile(`(?m)^(?:Pages free|File-backed pages|Pages purgeable):\s+(\d+)\.`)
)

// vmAvailable reads vm_stat and gives the memory that programs can take without pushing others out, in bytes: the free pages,
// the copies of files (macOS drops them, and reads them again if need be) and the purgeable ones (their program said that
// they may go). The last two are what Activity Monitor calls cached files. The speculative pages are copies of files, already
// counted there. The inactive pages are left out: most hold data of programs, that macOS would have to compress.
func vmAvailable(text string) (uint64, error) {
	size, pages := vmPageSize.FindStringSubmatch(text), vmPages.FindAllStringSubmatch(text, -1)
	if size == nil || len(pages) != 3 {
		return 0, errors.New("vm_stat: page size or page counts not found")
	}
	n := uint64(0)
	for _, m := range pages {
		count, err := strconv.ParseUint(m[1], 10, 64)
		if err != nil {
			return 0, fmt.Errorf("vm_stat: %w", err)
		}
		n += count
	}
	bytes, err := strconv.ParseUint(size[1], 10, 64)
	return n * bytes, err
}

// macName reads sw_vers: "macOS 14.4.1 (23E224)".
func macName(text string) string {
	v := map[string]string{}
	for line := range strings.Lines(text) {
		if key, value, ok := strings.Cut(line, ":"); ok {
			v[key] = strings.TrimSpace(value)
		}
	}
	if v["ProductVersion"] == "" {
		return "macOS"
	}
	name := "macOS " + v["ProductVersion"]
	if v["BuildVersion"] != "" {
		name += " (" + v["BuildVersion"] + ")"
	}
	return name
}

// macVersion reads what macName wrote.
func macVersion(name string) (major, minor int, ok bool) {
	n, _ := fmt.Sscanf(name, "macOS %d.%d", &major, &minor)
	return major, minor, n > 0
}

var (
	psLine = regexp.MustCompile(`(?m)^\s*(\d+)\s+(\d+)\s+(\S.*)$`)
	macApp = regexp.MustCompile(`/([^/]+)\.app/`)
)

// parsePS reads `ps -axo pid=,rss=,comm=`: KiB of memory, and the path of the program. The helpers of an application count
// for it. Out: the parts of macOS, that nobody can close, and Omnitalon.
func parsePS(text string) []process {
	var out []process
	for _, m := range psLine.FindAllStringSubmatch(text, -1) {
		file := strings.TrimSpace(m[3])
		if strings.HasPrefix(file, "/System/Library/") || strings.HasPrefix(file, "/usr/libexec/") || strings.HasPrefix(file, "/usr/sbin/") {
			continue
		}
		name := path.Base(file)
		if app := macApp.FindStringSubmatch(file); app != nil {
			name = app[1]
		}
		if name == "kernel_task" || strings.EqualFold(name, "omnitalon") {
			continue
		}
		pid, _ := strconv.Atoi(m[1])
		kib, _ := strconv.Atoi(m[2])
		out = append(out, process{PID: pid, Name: name, UsedMiB: kib >> 10})
	}
	return out
}
