package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/Omniatek-fr/omnitalon/internal/hardware"
)

// Every name here is invented.

func TestMaskHidesTheUserAndThePC(t *testing.T) {
	windows := identity{homes: []string{`C:\Users\Zoé Lormont`}, users: []string{"Zoé Lormont", "Zoé", "Lormont", "al"}, hosts: []string{"SALON-ZL", "salon-zl.lan"}}
	linux := identity{homes: []string{"/srv/people/lormont"}, users: []string{"lormont"}, hosts: []string{"salon"}}
	plain := identity{users: []string{".", "Windows User", "Windows", "User", "debian", "nvidia"}, hosts: []string{"debian"}}
	for _, c := range []struct {
		id         identity
		text, want string
	}{
		{windows, `loaded C:\Users\Zoé Lormont\AppData\Local\Omnitalon\ggml-vulkan.dll`, `loaded <home>\AppData\Local\Omnitalon\ggml-vulkan.dll`},
		{windows, `"c:\\users\\zoé lormont\\x" c:/Users/ZOÉ LORMONT/y`, `"<home>\\x" <home>/y`},
		{windows, `C:\Users\ZOLORM~1\AppData\Local\Temp`, `C:\Users\<user>\AppData\Local\Temp`},
		{windows, `D:\Users\someone else\models`, `D:\Users\<user>\models`},
		{windows, "salon-zl.lan, Salon-ZL, SALON-ZL\\Zoé", `<pc>, <pc>, <pc>\<user>`},
		{windows, "total 12, al 3, LORMONTbackup", "total 12, <user> 3, <user>backup"},
		{windows, "GPU-1a2b3c4d-1111-2222-3333-1234567890ab\nSerial Number : 0324718001234\nboard serial=AB-12 34\n", "<serial>\nSerial Number : <serial>\nboard serial=<serial>\n"},
		{windows, "serial_number: 03247\nSerialNumber=0324\nSerial 0324718001234\nS/N 12345, S/N: X1\ngpu_serial=77\nSerial No. 5-A", "serial_number: <serial>\nSerialNumber=<serial>\nSerial <serial>\nS/N <serial>, S/N: <serial>\ngpu_serial=<serial>\nSerial No. <serial>"},
		{windows, "serial port closed, deserialized 12 classes/names", "serial port closed, deserialized 12 classes/names"},
		{plain, "Windows 11 (10.0.26100), Debian. NVIDIA", "Windows 11 (10.0.26100), Debian. NVIDIA"},
		{plain, `C:\Users\Windows User\x /home/user/x Windows User on DEBIAN`, `C:\Users\<user>\x /home/<user>/x <user> on DEBIAN`},
		{identity{users: []string{"home", "serial"}, hosts: []string{"pc"}}, "/home/x/y PC serial=12", "/<user>/<user>/y <pc> <user>=<serial>"},
		{windows, "00-11-22-aa-bb-cc S-1-5-21-1004336348-1177238915-682003330-1001", "<serial> <serial>"},
		{linux, "/srv/people/lormont/.local/share /home/lormont/x lormont@salon", "<home>/.local/share /home/<user>/x <user>@<pc>"},
		{linux, "0000:03:00.0 luid_0x00000000_0x0000d3b4_phys_0 = 2147483648", "0000:03:00.0 luid_0x00000000_0x0000d3b4_phys_0 = 2147483648"},
	} {
		if got := c.id.mask(c.text); got != c.want {
			t.Errorf("%q\n gave %q\n want %q", c.text, got, c.want)
		}
	}
}

func TestDiagHidesTheProgramsOfTheUser(t *testing.T) {
	m := hardware.Machine{
		Cards:    []hardware.Card{{Name: "Invented Card", Kind: hardware.Dedicated, TotalMiB: 8192, FreeMiB: 1000}},
		Programs: []hardware.Program{{Name: "ollama.exe", UsedMiB: 4000}, {Name: "secret-game.exe", UsedMiB: 3000}},
	}
	machine, warnings := understood(m)
	for _, text := range []string{machine, warnings} {
		if strings.Contains(text, "secret-game") || !strings.Contains(text, "ollama.exe") || !strings.Contains(text, "(another program)") {
			t.Errorf("got\n%s", text)
		}
	}
}

// The whole command, with an engine that says private things.
func TestDiagIsMasked(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the false engine is a shell script")
	}
	home := filepath.Join(t.TempDir(), "lormont")
	t.Setenv("HOME", home)
	t.Setenv("XDG_DATA_HOME", "")
	t.Setenv("USER", "lormont")
	t.Setenv("HF_TOKEN", "invented-token")
	t.Setenv("INVENTED_API_KEY", "invented-key")
	bin := filepath.Join(home, ".local", "share", "omnitalon", "omnitalon-engine", "vulkan", "llama-server")
	if err := os.MkdirAll(filepath.Dir(bin), 0o755); err != nil {
		t.Fatal(err)
	}
	script := "#!/bin/sh\necho \"loaded $0 for lormont on $(uname -n), $HF_TOKEN $INVENTED_API_KEY\"\necho 'Available devices:'\necho '  Vulkan0: Invented Card (8192 MiB, 7000 MiB free)'\nexit 3\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "diag.txt")
	if code := runDiag([]string{"--out", out}); code != 0 {
		t.Fatalf("code %d", code)
	}
	b, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	text := string(b)
	for _, want := range []string{"Vulkan0: Invented Card (8192 MiB, 7000 MiB free)", "exit status 3 (code 0x3)", "loaded <home>/.local/share/omnitalon/", `"ram_total_mib"`} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in\n%s", want, text)
		}
	}
	host, _ := os.Hostname()
	for _, private := range []string{"lormont", host, home, "invented-token", "invented-key"} {
		if private != "" && strings.Contains(strings.ToLower(text), strings.ToLower(private)) {
			t.Errorf("%q is in\n%s", private, text)
		}
	}
}
