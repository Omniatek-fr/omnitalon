package hardware

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

// NoWindow does nothing here: only Windows opens a window for a console program.
func NoWindow(*exec.Cmd) {}

func smiFolders() []string { return []string{"/usr/bin/nvidia-smi"} }

func systemCards(nvidia []Card, apps []process, ramFreeMiB int, _ bool, t trace) ([]Card, []process, error) {
	bus, err := pciCards("/sys/bus/pci/devices", ramFreeMiB, t)
	if err != nil {
		t("pci bus", "", err)
	}
	return joinBus(nvidia, bus), apps, err
}

// joinBus puts together the cards of nvidia-smi and those of the bus: the same address is the same card.
func joinBus(nvidia, bus []Card) []Card {
	out := slices.Clone(nvidia)
	for _, c := range bus {
		if !slices.ContainsFunc(nvidia, func(n Card) bool { return n.ID == c.ID }) {
			out = append(out, c)
		}
	}
	slices.SortFunc(out, func(a, b Card) int { return strings.Compare(a.ID, b.ID) })
	return out
}

// pciCards reads the graphics cards of the bus, with or without a driver.
func pciCards(root string, ramFreeMiB int, t trace) ([]Card, error) {
	devices, err := os.ReadDir(root)
	var out []Card
	for _, d := range devices {
		dir := filepath.Join(root, d.Name())
		if !strings.HasPrefix(text(dir, "class"), "0x03") { // display controllers
			continue
		}
		vendorID, deviceID := hexID(text(dir, "vendor")), hexID(text(dir, "device"))
		link, _ := os.Readlink(filepath.Join(dir, "driver"))
		driver := filepath.Base(link)
		raw := fmt.Sprintf("class %s, vendor %04x, device %04x, driver %s\n", text(dir, "class"), vendorID, deviceID, driver)
		vendor, ok := vendorOf(vendorID)
		if !ok {
			t("pci "+d.Name(), raw+"left out", nil)
			continue
		}
		c := Card{ID: d.Name(), Name: pciName(vendorID, deviceID), Vendor: vendor, Kind: Dedicated, Source: "sysfs", TotalMiB: -1, FreeMiB: -1, UtilPct: -1, TempC: -1}
		var why error
		switch {
		case vendorID == pciIntel && c.ID == "0000:00:02.0": // the integrated card always has this address, whatever its driver
			c.Kind = Shared
		case driver == "amdgpu":
			raw += amd(&c, dir, ramFreeMiB)
		case driver == "radeon": // the driver of old cards does not tell an integrated one, and llama.cpp cannot compute through it
			c.Kind = Shared
		case driver == "i915" || driver == "xe":
			var said string
			said, why = intel(&c, dir, driver)
			raw += said
		}
		t("pci "+d.Name(), raw, why)
		out = append(out, c)
	}
	return out, err
}

// amd reads the files that the amdgpu driver opens to everybody, and returns them as they are.
func amd(c *Card, dir string, ramFreeMiB int) string {
	raw := ""
	read := func(file string) (uint64, bool) {
		s := text(dir, file)
		raw += fmt.Sprintf("%s %q\n", file, s)
		n, err := strconv.ParseUint(s, 10, 64)
		return n, err == nil
	}
	total, totalOK := read("mem_info_vram_total")
	used, usedOK := read("mem_info_vram_used")
	pcTotal, pcTotalOK := read("mem_info_gtt_total")
	pcUsed, pcUsedOK := read("mem_info_gtt_used")
	if n, ok := read("gpu_busy_percent"); ok {
		c.UtilPct = int(n)
	}
	sensors, _ := filepath.Glob(filepath.Join(dir, "hwmon", "hwmon*"))
	apu := false
	for _, s := range sensors {
		at, _ := filepath.Rel(dir, s)
		if n, ok := read(filepath.Join(at, "temp1_input")); ok {
			c.TempC = int(n / 1000)
		}
		read(filepath.Join(at, "in1_label"))
		apu = apu || text(s, "in1_label") == "vddnb" // the voltage of the memory controller of a processor
	}
	switch {
	case !totalOK:
	case apu || total <= 1<<30: // no useful model fits in one gibibyte: it counts as integrated
		c.Kind = Shared
		if pcTotalOK {
			free := -1
			c.TotalMiB, free = sharedMemory(total, used, pcTotal, pcUsed, ramFreeMiB)
			if usedOK && pcUsedOK {
				c.FreeMiB = free
			}
		}
	default:
		c.TotalMiB = int(total >> 20)
		if usedOK {
			c.FreeMiB = minus(total, used)
		}
	}
	return raw
}

func text(dir, file string) string {
	b, _ := os.ReadFile(filepath.Join(dir, file))
	return strings.TrimSpace(string(b))
}

func hexID(s string) uint32 {
	n, _ := strconv.ParseUint(strings.TrimPrefix(s, "0x"), 16, 32)
	return uint32(n)
}

// pciName finds the name of a card in the list that most distributions ship: Linux itself knows only numbers.
func pciName(vendorID, deviceID uint32) string {
	brand := map[uint32]string{pciNVIDIA: "NVIDIA", pciAMD: "AMD", pciIntel: "Intel"}[vendorID]
	for _, list := range []string{"/usr/share/misc/pci.ids", "/usr/share/hwdata/pci.ids"} {
		f, err := os.Open(list)
		if err != nil {
			continue
		}
		name := findPCI(bufio.NewScanner(f), vendorID, deviceID)
		f.Close()
		if name != "" {
			return strings.TrimSpace(brand + " " + name)
		}
	}
	return strings.TrimSpace(fmt.Sprintf("%s %04x:%04x", brand, vendorID, deviceID))
}

// findPCI reads pci.ids: "1002  Vendor", then "<tab>73bf  Navi 21 [Radeon RX 6800/6800 XT]" for its devices. The name sold
// is between brackets.
func findPCI(lines *bufio.Scanner, vendorID, deviceID uint32) string {
	vendor, device := fmt.Sprintf("%04x  ", vendorID), fmt.Sprintf("\t%04x  ", deviceID)
	inside := false
	for lines.Scan() {
		l := lines.Text()
		switch {
		case l == "" || l[0] == '#':
		case l[0] != '\t':
			if inside {
				return ""
			}
			inside = strings.HasPrefix(l, vendor)
		case inside && strings.HasPrefix(l, device):
			name := l[len(device):]
			if i := strings.LastIndexByte(name, '['); i >= 0 && strings.HasSuffix(name, "]") {
				name = name[i+1 : len(name)-1]
			}
			return name
		}
	}
	return ""
}

func ram() (total, free uint64, err error) {
	b, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return 0, 0, err
	}
	total, ok1 := meminfo(string(b), "MemTotal")
	free, ok2 := meminfo(string(b), "MemAvailable")
	if !ok1 || !ok2 {
		return 0, 0, fmt.Errorf("/proc/meminfo: no total or no available memory")
	}
	return total, free, nil
}

func meminfo(text, key string) (bytes uint64, ok bool) {
	for line := range strings.Lines(text) {
		if f := strings.Fields(line); len(f) >= 2 && f[0] == key+":" {
			kib, err := strconv.ParseUint(f[1], 10, 64)
			return kib << 10, err == nil
		}
	}
	return 0, false
}

func diskFree(dir string) (uint64, error) {
	var s unix.Statfs_t
	if err := unix.Statfs(dir, &s); err != nil {
		return 0, fmt.Errorf("statfs: %w", err)
	}
	return s.Bavail * uint64(s.Bsize), nil
}

func cpuName() string {
	b, _ := os.ReadFile("/proc/cpuinfo")
	for line := range strings.Lines(string(b)) {
		if key, value, ok := strings.Cut(line, ":"); ok && strings.TrimSpace(key) == "model name" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

func fastCores() int { return 0 }

func osVersion() string {
	b, _ := os.ReadFile("/etc/os-release")
	return osRelease(string(b))
}

func osRelease(text string) string {
	for line := range strings.Lines(text) {
		if v, ok := strings.CutPrefix(line, "PRETTY_NAME="); ok {
			return strings.Trim(strings.TrimSpace(v), `"'`)
		}
	}
	return "Linux"
}
