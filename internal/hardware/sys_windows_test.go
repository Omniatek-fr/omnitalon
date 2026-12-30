package hardware

import (
	"os"
	"strings"
	"testing"
	"unsafe"
)

// These tests ask the real Windows. They pass on a PC, and on a virtual machine without a card.

// The sizes that Windows expects on 64 bits. A wrong one does not compile.
var (
	_ = [1]int{}[unsafe.Sizeof(adapterDesc{})-312]
	_ = [1]int{}[unsafe.Offsetof(adapterDesc{}.dedicatedVideo)-272]
	_ = [1]int{}[unsafe.Offsetof(adapterDesc{}.luid)-296]
	_ = [1]int{}[unsafe.Offsetof(adapterDesc{}.flags)-304]
	_ = [1]int{}[unsafe.Sizeof(memoryStatus{})-64]
)

func TestDXGIAdapters(t *testing.T) {
	list, err := dxgiAdapters()
	for _, a := range list {
		t.Log(a)
		if a.Name == "" || a.VendorID == 0 || a.LUID == "0x00000000_0x00000000" {
			t.Errorf("a badly read adapter: %+v", a)
		}
	}
	if len(list) == 0 { // Windows always has its software adapter
		t.Fatalf("no adapter: %v", err)
	}
	if err != nil {
		t.Logf("DXCore is missing, normal before Windows 10 version 2004: %v", err)
		return
	}
	for _, a := range list { // of the adapters of Microsoft, on a PC without a card, DXCore may say nothing
		if a.listed() && a.Integrated < 0 {
			t.Errorf("DXCore did not say whether the card is integrated: %+v", a)
		}
	}
}

// The counters of the disks exist everywhere: they prove the calls, and that English names work on any Windows.
func TestPDH(t *testing.T) {
	values, errs := pdhRead([]string{`\LogicalDisk(*)\Free Megabytes`, `\No Such Object(*)\Nothing`, `\GPU Adapter Memory(*)\Dedicated Usage`})
	total := false
	for _, v := range values[0] {
		t.Log(v.Name, v.Value)
		total = total || v.Name == "_Total" && v.Value > 0 && v.Status <= 1
	}
	if errs[0] != nil || !total {
		t.Errorf("disk counters: %v, %v", values[0], errs[0])
	}
	if errs[1] == nil {
		t.Error("a counter that does not exist gave no error")
	}
	t.Log("cards:", values[2], errs[2])
	for _, v := range values[2] {
		if _, _, ok := v.split(); !ok {
			t.Errorf("instance %q is not understood", v.Name)
		}
	}
}

func TestProcessNames(t *testing.T) {
	names, err := processNames()
	if err != nil || !strings.HasSuffix(names[os.Getpid()], ".exe") {
		t.Errorf("own process %q, %v", names[os.Getpid()], err)
	}
}

// Whatever Windows says, the reading ends, and `go test -v` shows it.
func TestDiagnose(t *testing.T) {
	m := Diagnose(t.Context(), t.TempDir(), func(source, text string, err error) { t.Logf("%s: %v\n%s", source, err, text) })
	if !strings.HasPrefix(m.OSVersion, "Windows ") || strings.Contains(m.OSVersion, "(0.") {
		t.Errorf("version %q", m.OSVersion)
	}
	t.Logf("%+v", m)
}
