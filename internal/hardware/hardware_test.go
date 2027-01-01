package hardware

import (
	"context"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"
	"unicode/utf16"
)

// Every value here is invented.

func TestParseSMI(t *testing.T) {
	cards, driver := parseSMI("00000000:0A:00.0, NVIDIA GeForce RTX 4070, 12282, 10950, 3, 41, 580.10\r\n" +
		"Unable to determine the device handle for GPU1: 0000:0B:00.0: Unknown Error\n" +
		"00000000:0C:00.0, NVIDIA T400, 2048, [N/A], [Not Supported], 38, 580.10\n")
	want := []Card{
		{ID: "0000:0a:00.0", Name: "NVIDIA GeForce RTX 4070", Vendor: "nvidia", Kind: Dedicated, Source: "nvidia-smi", TotalMiB: 12282, FreeMiB: 10950, UtilPct: 3, TempC: 41},
		{ID: "0000:0c:00.0", Name: "NVIDIA T400", Vendor: "nvidia", Kind: Dedicated, Source: "nvidia-smi", TotalMiB: 2048, FreeMiB: -1, UtilPct: -1, TempC: 38},
	}
	if !reflect.DeepEqual(cards, want) || driver != "580.10" {
		t.Errorf("got %+v, driver %q", cards, driver)
	}
	if cards, driver := parseSMI("NVIDIA-SMI has failed because it couldn't communicate with the NVIDIA driver."); cards != nil || driver != "" {
		t.Errorf("an error message gave %v, %q", cards, driver)
	}
}

func TestCUDAHeader(t *testing.T) {
	defer func(f func(context.Context, ...string) (string, error)) { runSMI = f }(runSMI)
	for header, want := range map[string]string{
		"| NVIDIA-SMI 580.10    Driver Version: 580.10    CUDA Version: 13.0     |\n":     "13.0",
		"| NVIDIA-SMI 599.10    KMD Version: 599.10    CUDA UMD Version: 13.9     |\n":    "13.9",
		"| NVIDIA-SMI 580.10    Driver Version: 580.10    CUDA Version: N/A      |\n":     "",
		"NVIDIA-SMI has failed because it couldn't communicate with the NVIDIA driver.\n": "",
	} {
		runSMI = func(context.Context, ...string) (string, error) {
			return header + "|=====|\n| Processes: |\n| 0  1234  C  /home/someone/secret-game |\n", nil
		}
		said := ""
		got := smiCUDA(t.Context(), func(_, text string, _ error) { said = text })
		if got != want {
			t.Errorf("%q gave %q", header, got)
		}
		if strings.Contains(said, "secret-game") {
			t.Error("the trace holds the programs of the user")
		}
	}
}

func TestAppNameIsNotTakenFromTheArguments(t *testing.T) {
	for field, want := range map[string]string{
		"/opt/google/chrome/chrome --type=gpu-process --user-data-dir=/home/bob/secret": "chrome",
		"/usr/bin/python3 -m tool /home/bob/secret":                                     "python3",
		"python3 /home/bob/secret.py":                                                   "python3",
		"/opt/My Tools/llama-server":                                                    "llama-server",
		`C:\Games\Big - Bad -x\game.exe`:                                                "game.exe",
	} {
		if got := parseApps("10, " + field + ", 300\n"); len(got) != 1 || got[0].Name != want {
			t.Errorf("%q gave %v", field, got)
		}
	}
}

func TestProgramsServersFirstThenBiggest(t *testing.T) {
	apps := parseApps("10, C:\\Games\\Big, Bad\\game.exe, 3000\n11, C:\\x\\ollama.exe, [N/A]\n12, [Insufficient Permissions], [N/A]\n13, /usr/bin/tiny, 5\n14, /opt/llama-server, 700\n15, /opt/llama-server, 800\n16, dwm.exe, 900\n")
	got := programs(apps)
	want := []Program{{"llama-server", 1500}, {"ollama.exe", -1}, {"game.exe", 3000}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v", got)
	}
	many := []process{}
	for _, c := range "abcdefghijk" {
		many = append(many, process{PID: 100, Name: string(c), UsedMiB: 100})
	}
	if n := len(programs(many)); n != 8 {
		t.Errorf("%d programs", n)
	}
}

const gib = 1 << 30

func TestJoinCardsOnWindows(t *testing.T) {
	amd := adapter{Name: "AMD Radeon RX 7800 XT", VendorID: pciAMD, Dedicated: 16 * gib, Shared: 16 * gib, LUID: "0x00000000_0x0000d3b4", Integrated: 0}
	apu := adapter{Name: "AMD Radeon(TM) Graphics", VendorID: pciAMD, Dedicated: 4 * gib, Shared: 14 * gib, LUID: "0x00000000_0x0000e001", Integrated: 1}
	geforce := adapter{Name: "NVIDIA GeForce RTX 4070", VendorID: pciNVIDIA, Dedicated: 12 * gib, LUID: "0x00000001_0x0000abcd", Integrated: 0}
	basic := adapter{Name: "Microsoft Basic Render Driver", VendorID: 0x1414, Flags: adapterSoftware, LUID: "0x00000000_0x0000aaaa", Integrated: 0}
	c := counters{
		Dedicated: []instance{{"luid_0x00000000_0x0000D3B4_phys_0", 3 * gib, 0}, {"luid_0x00000000_0x0000E001_phys_0", gib, 1}, {"luid_0x00000001_0x0000ABCD_phys_0", gib, 0}},
		Shared:    []instance{{"luid_0x00000000_0x0000E001_phys_0", 2 * gib, 0}},
	}
	smi := []Card{{ID: "0000:01:00.0", Name: geforce.Name, Vendor: "nvidia", Kind: Dedicated, TotalMiB: 12282, FreeMiB: 9000}}
	all := []adapter{amd, apu, geforce, basic}

	got := joinCards(smi, all, c, 5000)
	if len(got) != 3 || got[0].ID != "0000:01:00.0" {
		t.Fatalf("a card seen by two sources must appear once, and a software one never: %+v", got)
	}
	if g := got[1]; g.Kind != Dedicated || g.TotalMiB != 16384 || g.FreeMiB != 13312 || g.UtilPct != -1 || g.Source != "dxgi+pdh" || g.ID != "luid_0x00000000_0x0000d3b4" {
		t.Errorf("AMD card: %+v", g)
	}
	if g := got[2]; g.Kind != Shared || g.TotalMiB != 18*1024 || g.FreeMiB != 3*1024+5000 { // its memory of the PC stops at what the PC has left
		t.Errorf("integrated card: %+v", g)
	}

	if got := joinCards(nil, []adapter{geforce}, c, 5000); len(got) != 1 || got[0].FreeMiB != 11264 {
		t.Errorf("NVIDIA card without nvidia-smi: %+v", got)
	}
	if got := joinCards(nil, []adapter{amd}, counters{}, 5000); got[0].TotalMiB != 16384 || got[0].FreeMiB != -1 {
		t.Errorf("without a counter the free memory is unknown: %+v", got)
	}
	bad := counters{Dedicated: []instance{{"luid_0x00000000_0x0000D3B4_phys_0", 0, 0xC0000BBA}}}
	if got := joinCards(nil, []adapter{amd}, bad, 5000); got[0].FreeMiB != -1 {
		t.Errorf("a value with an error status was believed: %+v", got)
	}
}

func TestKindWithoutDXCore(t *testing.T) {
	for _, c := range []struct {
		vendor uint32
		mib    uint64
		want   string
	}{{pciIntel, 128, Shared}, {pciIntel, 16000, Dedicated}, {pciAMD, 512, Shared}, {pciAMD, 8176, Dedicated}, {pciNVIDIA, 1024, Dedicated}} {
		if got := (adapter{VendorID: c.vendor, Dedicated: c.mib << 20, Integrated: -1}).kind(); got != c.want {
			t.Errorf("%04x with %d MiB: %s", c.vendor, c.mib, got)
		}
	}
}

func TestJoinProcesses(t *testing.T) {
	adapters := []adapter{{VendorID: pciAMD, Dedicated: 8 * gib, LUID: "0x00000000_0x00000001"}, {VendorID: pciIntel, Integrated: 1, LUID: "0x00000000_0x00000002"}}
	name := func(pid, l string) string { return "pid_" + pid + "_luid_0x00000000_0x0000000" + l + "_phys_0" }
	c := counters{
		ProcDedicated: []instance{{name("100", "1"), 2 * gib, 0}, {name("4", "1"), gib, 0}, {name("101", "1"), 90 * gib, 0}, {name("102", "9"), gib, 0}, {name("999", "1"), gib, 0}},
		ProcShared:    []instance{{name("100", "1"), gib, 0}, {name("103", "2"), gib, 0}},
	}
	names := map[int]string{4: "System", 100: "game.exe", 101: "swollen.exe", 102: "elsewhere.exe", 103: "browser.exe", 104: "x"}
	got := joinProcesses(joinCards(nil, adapters, c, 5000), adapters, c, names, []process{{100, "game.exe", -1}, {200, "python.exe", -1}})
	want := []process{{100, "game.exe", 2048}, {101, "swollen.exe", -1}, {200, "python.exe", -1}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v", got)
	}
}

// A laptop: what runs on the integrated card must not be blamed on the idle dedicated one.
func TestProgramsOfTheIntegratedCard(t *testing.T) {
	const rtx, igpu = "luid_0x00000000_0x00000001_phys_0", "luid_0x00000000_0x00000002_phys_0"
	adapters := []adapter{{Name: "RTX", VendorID: pciNVIDIA, Dedicated: 8 * gib, LUID: "0x00000000_0x00000001"}, {Name: "Intel", VendorID: pciIntel, Dedicated: 128 << 20, Shared: 16 * gib, Integrated: 1, LUID: "0x00000000_0x00000002"}}
	counts := counters{
		Dedicated:     []instance{{rtx, 192 << 20, 0}},
		ProcDedicated: []instance{{"pid_100_" + rtx, 100 << 20, 0}, {"pid_101_" + igpu, 64 << 20, 0}},
		ProcShared:    []instance{{"pid_100_" + igpu, gib, 0}, {"pid_101_" + igpu, gib, 0}, {"pid_102_" + igpu, 2 * gib, 0}},
	}
	names := map[int]string{100: "game.exe", 101: "python.exe", 102: "chrome.exe"}
	smi := []Card{{Name: "RTX", Kind: Dedicated, TotalMiB: 8192, FreeMiB: 8000}}
	for name, c := range map[string]struct {
		smi      []Card
		adapters []adapter
		want     []Program
	}{
		"both cards":                    {smi, adapters, []Program{{"game.exe", 100}}},
		"without nvidia-smi":            {nil, adapters, []Program{{"game.exe", 100}}},
		"dedicated card unseen by DXGI": {smi, adapters[1:], []Program{}},
		"integrated card alone":         {nil, adapters[1:], []Program{{"python.exe", 1088}, {"chrome.exe", 2048}, {"game.exe", 1024}}},
	} {
		m := Machine{Cards: joinCards(c.smi, c.adapters, counts, 5000)}
		m.Programs = programs(joinProcesses(m.Cards, c.adapters, counts, names, nil))
		if !reflect.DeepEqual(m.Programs, c.want) {
			t.Errorf("%s: %v", name, m.Programs)
		}
		if b := Busy(m); len(b) > 0 {
			t.Errorf("%s: %v", name, b)
		}
	}
}

func TestParsePDH(t *testing.T) {
	const base = 0x7ff000001000
	build := func(count int, names ...string) []byte {
		buf := make([]byte, count*pdhItemSize)
		for i, n := range names {
			binary.LittleEndian.PutUint64(buf[i*pdhItemSize:], base+uint64(len(buf)))
			binary.LittleEndian.PutUint32(buf[i*pdhItemSize+8:], uint32(i))
			binary.LittleEndian.PutUint64(buf[i*pdhItemSize+16:], uint64(1000+i))
			for _, u := range utf16.Encode([]rune(n + "\x00")) {
				buf = binary.LittleEndian.AppendUint16(buf, u)
			}
		}
		return buf
	}
	got := parsePDH(build(2, "luid_a", "é"), base, 2)
	if !reflect.DeepEqual(got, []instance{{"luid_a", 1000, 0}, {"é", 1001, 1}}) {
		t.Errorf("got %v", got)
	}
	broken := build(2, "ok")        // the second name points to address 0
	broken = broken[:len(broken)-1] // the end of the first name is cut
	if got := parsePDH(broken, base, 50); len(got) != 1 || got[0].Name != "ok" {
		t.Errorf("got %v", got)
	}
}

func TestBusy(t *testing.T) {
	card := func(total, free, util int) Card {
		return Card{Name: "card", Kind: Dedicated, TotalMiB: total, FreeMiB: free, UtilPct: util}
	}
	server := []Program{{"ollama", 900}, {"game", 100}}
	for name, c := range map[string]struct {
		m    Machine
		want string
	}{
		"a desktop":                    {Machine{Cards: []Card{card(12288, 10000, 12)}}, ""},
		"a game":                       {Machine{Cards: []Card{card(12288, 6000, 12)}}, "card.busy"},
		"small card, half taken":       {Machine{Cards: []Card{card(4096, 2048, 0)}}, "card.busy"},
		"computing":                    {Machine{Cards: []Card{card(12288, 12000, 90)}}, "card.busy"},
		"load unknown":                 {Machine{Cards: []Card{card(12288, 12000, -1)}}, ""},
		"a model server holds a model": {Machine{Cards: []Card{card(24576, 23000, 0)}, Programs: server}, "card.busy"},
		"memory unknown":               {Machine{Cards: []Card{card(8192, -1, -1)}}, "card.unmonitored"},
		"integrated only":              {Machine{Cards: []Card{{Kind: Shared, TotalMiB: 8000, FreeMiB: -1}}}, ""},
		"no card":                      {Machine{}, ""},
	} {
		codes := []string{}
		for _, f := range Busy(c.m) {
			codes = append(codes, f.Code)
		}
		if got := strings.Join(codes, ","); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
	f := Busy(Machine{Cards: []Card{card(8192, 1000, 5)}, Programs: server})[0]
	if want := []string{"ollama", "game"}; !reflect.DeepEqual(f.Params["programs"], want) || f.Params["used_mib"] != 7192 || f.Params["card"] != "card" {
		t.Errorf("params %v", f.Params)
	}
}

func TestSampleIsNotRepeatedWithinTwoSeconds(t *testing.T) {
	defer func(f func(context.Context, ...string) (string, error)) { runSMI = f }(runSMI)
	last.at = time.Time{} // whatever ran before
	calls := 0
	runSMI = func(context.Context, ...string) (string, error) {
		calls++
		return "", errors.New("absent")
	}
	first := Sample(t.Context())
	if second := Sample(t.Context()); calls != 1 || second.RAMTotalMiB != first.RAMTotalMiB {
		t.Errorf("%d readings", calls)
	}
	if first.Cards == nil || first.Programs == nil || first.RAMTotalMiB <= 0 || first.DiskFreeMiB != -1 {
		t.Errorf("%+v", first)
	}
}

func TestMountPoint(t *testing.T) {
	for _, c := range []struct{ goos, dir, want string }{
		{"darwin", "/Volumes/Disque 2/models", "/Volumes/Disque 2"},
		{"darwin", "/Users/someone/models", ""},
		{"linux", "/run/media/someone/USB/models", "/run/media/someone/USB"},
		{"linux", "/media/someone/USB", "/media/someone/USB"},
		{"linux", "/media/usb0/models", "/media/usb0"},
		{"linux", "/mnt/data/models", ""},
		{"linux", "/home/someone/media/models", ""},
	} {
		if got := mountPoint(c.goos, "someone", c.dir); got != c.want {
			t.Errorf("%s %s: %q, want %q", c.goos, c.dir, got, c.want)
		}
	}
	gone := map[string]string{"darwin": "/Volumes/omnitalon no such disk/models", "linux": "/media/omnitalon no such disk/models"}[runtime.GOOS]
	if runtime.GOOS == "windows" {
		for letter := 'B'; letter <= 'Z' && gone == ""; letter++ {
			if _, err := os.Stat(string(letter) + `:\`); err != nil {
				gone = string(letter) + `:\models`
			}
		}
	}
	if free, err := DiskFreeMiB(gone); gone != "" && (!errors.Is(err, ErrUnplugged) || free != -1) {
		t.Errorf("%s: %d, %v", gone, free, err)
	}
	if free, err := DiskFreeMiB(filepath.Join(t.TempDir(), "not", "yet")); err != nil || free <= 0 {
		t.Errorf("a folder to create: %d, %v", free, err)
	}
}

func TestReadThisPC(t *testing.T) {
	m := Read(t.Context(), t.TempDir()+"/not/yet")
	if m.RAMTotalMiB <= 0 || m.RAMFreeMiB <= 0 || m.DiskFreeMiB <= 0 || m.CPU == "" || m.OSVersion == "" || m.Threads < 1 {
		t.Errorf("%+v", m)
	}
}

func TestWindowsName(t *testing.T) {
	for want, got := range map[string]string{
		"Windows 10 (10.0.19045)":     windowsName(10, 0, 19045, true),
		"Windows 11 (10.0.26100)":     windowsName(10, 0, 26100, true),
		"Windows Server (10.0.26100)": windowsName(10, 0, 26100, false),
	} {
		if got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}
