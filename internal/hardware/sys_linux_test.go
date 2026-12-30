package hardware

import (
	"bufio"
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Every value here is invented.

func device(t *testing.T, root, id, driver string, files map[string]string) {
	t.Helper()
	dir := filepath.Join(root, id)
	for name, content := range files {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if driver != "" {
		if err := os.Symlink("../../../../bus/pci/drivers/"+driver, filepath.Join(dir, "driver")); err != nil {
			t.Fatal(err)
		}
	}
}

func TestPCICards(t *testing.T) {
	root := t.TempDir()
	device(t, root, "0000:00:02.0", "i915", map[string]string{"class": "0x030000", "vendor": "0x8086", "device": "0x9999"})
	device(t, root, "0000:00:1f.0", "", map[string]string{"class": "0x060100", "vendor": "0x8086", "device": "0x0001"})
	device(t, root, "0000:03:00.0", "amdgpu", map[string]string{"class": "0x030000", "vendor": "0x1002", "device": "0x9998",
		"mem_info_vram_total": "17163091968", "mem_info_vram_used": "2147483648", "mem_info_gtt_total": "16000000000", "mem_info_gtt_used": "1000",
		"gpu_busy_percent": "7", "hwmon/hwmon3/temp1_input": "43000", "hwmon/hwmon3/in0_label": "vddgfx"})
	device(t, root, "0000:04:00.0", "amdgpu", map[string]string{"class": "0x038000", "vendor": "0x1002", "device": "0x9997",
		"mem_info_vram_total": "4294967296", "mem_info_vram_used": "1073741824", "mem_info_gtt_total": "8589934592", "mem_info_gtt_used": "0",
		"hwmon/hwmon4/in1_label": "vddnb"})
	device(t, root, "0000:05:00.0", "nouveau", map[string]string{"class": "0x030200", "vendor": "0x10de", "device": "0x9996"})
	device(t, root, "0000:06:00.0", "xe", map[string]string{"class": "0x030000", "vendor": "0x8086", "device": "0x9995"})
	device(t, root, "0000:07:00.0", "ast", map[string]string{"class": "0x030000", "vendor": "0x1a03", "device": "0x2000"})

	device(t, root, "0000:08:00.0", "radeon", map[string]string{"class": "0x030000", "vendor": "0x1002", "device": "0x9994"})

	cards, err := pciCards(root, 5000, silent)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]Card{}
	for _, c := range cards {
		got[c.ID] = c
	}
	if len(got) != 6 {
		t.Errorf("%d cards: %+v", len(got), cards)
	}
	if c := got["0000:00:02.0"]; c.Kind != Shared || c.TotalMiB != -1 {
		t.Errorf("integrated Intel: %+v", c)
	}
	if c := got["0000:03:00.0"]; c.Kind != Dedicated || c.TotalMiB != 16368 || c.FreeMiB != 14320 || c.UtilPct != 7 || c.TempC != 43 || c.Vendor != "amd" {
		t.Errorf("AMD card: %+v", c)
	}
	if c := got["0000:04:00.0"]; c.Kind != Shared || c.TotalMiB != 12288 || c.FreeMiB != 3072+5000 || c.UtilPct != -1 {
		t.Errorf("integrated AMD: %+v", c)
	}
	if c := got["0000:08:00.0"]; c.Kind != Shared || c.TotalMiB != -1 {
		t.Errorf("AMD card under the old driver: %+v", c)
	}
	for _, id := range []string{"0000:05:00.0", "0000:06:00.0"} {
		if c := got[id]; c.Kind != Dedicated || c.TotalMiB != -1 || c.FreeMiB != -1 {
			t.Errorf("unreadable card: %+v", c)
		}
	}

	joined := joinBus([]Card{{ID: "0000:05:00.0", Name: "from nvidia-smi", FreeMiB: 1}}, cards)
	if len(joined) != 6 || joined[3].Name != "from nvidia-smi" {
		t.Errorf("a card seen by two sources must appear once: %+v", joined)
	}
}

func TestIntegratedIntelWithoutDriver(t *testing.T) {
	root := t.TempDir()
	device(t, root, "0000:00:02.0", "", map[string]string{"class": "0x030000", "vendor": "0x8086", "device": "0x9999"})
	if cards, err := pciCards(root, 5000, silent); err != nil || len(cards) != 1 || cards[0].Kind != Shared {
		t.Errorf("%+v, %v", cards, err)
	}
}

func TestIntelRegions(t *testing.T) {
	answer := func(header int, regions ...[3]uint64) []byte {
		b := make([]byte, header)
		binary.LittleEndian.PutUint32(b, uint32(len(regions)))
		for _, r := range regions {
			one := make([]byte, regionSize)
			binary.LittleEndian.PutUint16(one, uint16(r[0]))
			binary.LittleEndian.PutUint64(one[8:], r[1])
			binary.LittleEndian.PutUint64(one[16:], r[2])
			b = append(b, one...)
		}
		return b
	}
	for _, header := range []int{xeHeader, i915Header} {
		b := answer(header, [3]uint64{0, 999, 9}, [3]uint64{1, 1000, 10}, [3]uint64{1, 1000, 20})
		if total, other := cardMemory(b, header); total != 2000 || other != 30 {
			t.Errorf("total %d, other %d", total, other)
		}
		if total, _ := cardMemory(b[:len(b)-1], header); total != 1000 {
			t.Errorf("a short answer gave %d", total)
		}
	}
}

func TestFindPCI(t *testing.T) {
	const list = "# a comment\n1001  Other\n\t9998  Wrong vendor\n1002  Maker\n\t9998  Chip 21 [Radeon RX 1/2]\n\t\t1002 9998  Board [no]\n\t9997  Plain\n1003  Next\n\t9996  Too far\n"
	for id, want := range map[uint32]string{0x9998: "Radeon RX 1/2", 0x9997: "Plain", 0x9996: ""} {
		if got := findPCI(bufio.NewScanner(strings.NewReader(list)), 0x1002, id); got != want {
			t.Errorf("%04x gave %q", id, got)
		}
	}
}

func TestMeminfo(t *testing.T) {
	const text = "MemTotal:       16000000 kB\nMemFree:  1 kB\nMemAvailable:    9000000 kB\n"
	if v, ok := meminfo(text, "MemAvailable"); !ok || v != 9000000<<10 {
		t.Errorf("%d %v", v, ok)
	}
	if _, ok := meminfo(text, "SwapTotal"); ok {
		t.Error("a missing value was read")
	}
}
