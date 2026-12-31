package share

import (
	"net/url"
	"os"
	"regexp"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/Omniatek-fr/omnitalon/internal/api"
	"github.com/Omniatek-fr/omnitalon/internal/fault"
	"github.com/Omniatek-fr/omnitalon/internal/hardware"
)

// Invented names only.
var who = Masker{Users: []string{"alice"}, Hosts: []string{"BOX-7"}, Homes: []string{`C:\Users\alice smith`}, Models: []string{`D:\Mes modèles`}}

func TestMaskHidesNamesPathsAndSerials(t *testing.T) {
	in := strings.Join([]string{
		`file D:\Mes modèles\sub\q4.gguf loaded`,
		`d:/mes modèles/q4.gguf`,
		`home C:\Users\alice smith\AppData\Local\omnitalon\x.log`,
		`other E:\stuff\a.bin and \\nas\share\b and /home/bob/c and /mnt/disk/d`,
		`user alice on BOX-7, alice_x too, Alice.`,
		`GPU-5f3a9c10-1b2c-4d5e-8f60-0123456789ab uuid=123e4567-e89b-12d3-a456-426614174000 Serial Number: ABC123XYZ`,
		`mac 00:1A:2B:3C:4D:5E hash 0123456789abcdef0123`,
		`pci 0000:03:00.0 stays`,
	}, "\n")
	out := who.Mask(in)
	for _, leak := range []string{"Mes mod", "mes mod", "smith", `E:\stuff`, "nas", "bob", "/mnt", "BOX-7", "5f3a9c10", "123e4567", "ABC123", "1A:2B", "0123456789abcdef"} {
		if strings.Contains(out, leak) {
			t.Errorf("%q leaks:\n%s", leak, out)
		}
	}
	for _, keep := range []string{"<models>", "<home>", "<user> on <pc>", "<user>_x too", "<user>.", "0000:03:00.0 stays", "Serial Number: <serial>"} {
		if !strings.Contains(out, keep) {
			t.Errorf("%q missing:\n%s", keep, out)
		}
	}
}

func TestMaskLeavesShortOrEmptyNamesAlone(t *testing.T) {
	m := Masker{Users: []string{"a", "."}, Hosts: []string{""}}
	if got := m.Mask("a cat at home"); got != "a cat at home" {
		t.Fatal(got)
	}
}

func answer() api.Answer {
	return api.Answer{
		Need: api.Need{Need: "documents", Length: "pages", Priority: "balanced", Formula: "express", TestLang: "fr"}, Ctx: 16384,
		Winner: api.Option{Ranked: api.Ranked{Name: "Modèle A", Score: 0.88, Lo: 0.8, Hi: 0.95, Asked: 60, ReadTPS: 812.34, WriteTPS: 45.6,
			TTFTS: 0.5, TimeS: 12.3, UsedMiB: 10240}, Quant: "Q4_K_M", Variant: "cuda13", Where: "card", Settings: []string{"ub/1024"}},
		GainPct: 14, Engine: "llama.cpp b12977", Bank: "2026.1",
		Machine: hardware.Machine{OS: "windows", OSVersion: "10.0.26100", CPU: "Test CPU", Threads: 12, RAMTotalMiB: 32768,
			Cards: []hardware.Card{{Name: "Test Card 12G", Vendor: "nvidia", TotalMiB: 12288}}, Driver: "570.1", CUDA: "12.8"},
	}
}

func TestCardInBothLanguages(t *testing.T) {
	fr := Card("fr", answer(), "1.0", who).Text
	en := Card("en", answer(), "1.0", who).Text
	for _, want := range []string{"Résultat Omnitalon", "Qualité: 88 % (80 - 95), 60 questions", "Lecture: 812,3 jetons/s", "Placé sur: la carte", "Réglages: ub/1024", "Banque de questions: 2026.1"} {
		if !strings.Contains(fr, want) {
			t.Errorf("fr lacks %q:\n%s", want, fr)
		}
	}
	for _, want := range []string{"Omnitalon result", "Quality: 88 % (80 - 95), 60 questions", "Reading: 812.3 tokens/s", "Placed on: card"} {
		if !strings.Contains(en, want) {
			t.Errorf("en lacks %q:\n%s", want, en)
		}
	}
	if Card("de", answer(), "1.0", who).Text != en {
		t.Error("an unknown language must fall back on English")
	}
	a := answer()
	a.Winner.ReadTPS, a.Winner.Score = -1, -1
	if c := Card("en", a, "1", who).Text; !strings.Contains(c, "Reading: unknown") || !strings.Contains(c, "Quality: unknown") {
		t.Errorf("a value not measured must not read as zero:\n%s", c)
	}
	a.Winner.Where = "spill"
	a.Winner.First = &api.Tally{Right: 9, Asked: 12}
	if c := Card("fr", a, "1", who).Text; !strings.Contains(c, "Qualité: 9 sur les 12 premières questions, une idée approximative") || !strings.Contains(c, "Placé sur: la carte et la mémoire") {
		t.Errorf("the first questions are missing:\n%s", c)
	}
}

func TestProblemMasksTheLogAndTheValues(t *testing.T) {
	f := Failure{Program: "1.0", Fault: *fault.New("engine.start", os.ErrNotExist, "reason", `cannot open D:\Mes modèles\a.gguf`,
		"log", []string{`C:\Users\alice smith\x.log: BOX-7 failed`}), Model: "m", Command: []string{`C:\Users\alice smith\llama-server.exe`, "-m", `D:\Mes modèles\a.gguf`},
		Log: []string{"line /home/bob/x"}, Machine: answer().Machine}
	p := Problem("en", f, who)
	for _, leak := range []string{"smith", "Mes mod", "BOX-7", "bob"} {
		if strings.Contains(p.Text, leak) {
			t.Errorf("%q leaks:\n%s", leak, p.Text)
		}
	}
	if !strings.Contains(p.Text, "Fault: engine.start") || !strings.Contains(p.Text, "<pc> failed") {
		t.Errorf("%s", p.Text)
	}
	if !strings.Contains(p.URL, "template=problem.yml") {
		t.Error(p.URL)
	}
}

// The programs of the user are not shared, except the model servers that everybody has.
func TestProblemHidesPrograms(t *testing.T) {
	f := fault.New("card.busy", nil, "programs", []string{"ollama.exe", "my-secret-game.exe"})
	if p := Problem("en", Failure{Fault: *f}, who).Text; strings.Contains(p, "secret") || !strings.Contains(p, "ollama") || f.Params["programs"].([]string)[1] != "my-secret-game.exe" {
		t.Errorf("%s", p)
	}
}

func TestLongTextIsCutInTheAddressOnly(t *testing.T) {
	f := Failure{Fault: *fault.New("internal", nil)}
	for i := range 400 {
		f.Log = append(f.Log, strings.Repeat("é", 40)+" line "+string(rune('a'+i%26)))
	}
	p := Problem("fr", f, Masker{})
	if len(p.URL) > MaxURL {
		t.Fatalf("%d bytes", len(p.URL))
	}
	if strings.Count(p.Text, "\n") < 400 {
		t.Fatal("the shown text lost lines")
	}
	u, err := url.Parse(p.URL)
	if err != nil {
		t.Fatal(err)
	}
	body := u.Query().Get("report")
	if !utf8.ValidString(body) || !strings.HasSuffix(body, "\n…") || !strings.HasPrefix(p.Text, strings.TrimSuffix(body, "\n…")) {
		t.Fatalf("bad cut: %q", body[max(0, len(body)-40):])
	}
	// One huge line: cut inside the line, on a rune.
	long := withURL("result.yml", "card", "t", strings.Repeat("é", 20000))
	if len(long.URL) > MaxURL || !utf8.ValidString(mustQuery(t, long.URL, "card")) {
		t.Fatal("single line not cut cleanly")
	}
	short := Card("en", answer(), "1", who)
	if strings.Contains(mustQuery(t, short.URL, "card"), "…") || mustQuery(t, short.URL, "card") != short.Text {
		t.Fatal("a short text must go whole")
	}
}

func mustQuery(t *testing.T, raw, key string) string {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return u.Query().Get(key)
}

// A form field is prefilled by its id: every key we send must be an id of the template, and the template must exist.
func TestEveryQueryKeyIsAnIdOfItsTemplate(t *testing.T) {
	cases := map[string]Text{"result.yml": Card("en", answer(), "1", who), "problem.yml": Problem("en", Failure{Fault: *fault.New("internal", nil)}, who)}
	for file, text := range cases {
		yml, err := os.ReadFile("../../.github/ISSUE_TEMPLATE/" + file)
		if err != nil {
			t.Fatal(err)
		}
		ids := map[string]bool{}
		for _, m := range regexp.MustCompile(`(?m)^\s+id:\s*(\S+)`).FindAllStringSubmatch(string(yml), -1) {
			ids[m[1]] = true
		}
		u, _ := url.Parse(text.URL)
		for k := range u.Query() {
			if k != "template" && k != "title" && !ids[k] {
				t.Errorf("%s: key %q is not an id of the template (%v)", file, k, ids)
			}
		}
		if u.Query().Get("template") != file {
			t.Errorf("%s: template %q", file, u.Query().Get("template"))
		}
	}
}

func TestMaskPathsWithSpacesOtherUnixFoldersAndNames(t *testing.T) {
	m := Masker{Users: []string{"alice", "Alice Martin"}, Hosts: []string{"BOX-7"}}
	for in, leak := range map[string]string{
		`load D:\Mes Modèles\a.gguf now`: "Mod",
		`load /models/x/a.gguf now`:      "models",
		`load ~/m.gguf now`:              "m.gguf",
		`Serial Number: AB 12`:           "12",
		`by Alice Martin today`:          "Martin",
		`\\nas\my share\b.bin ok`:        "share",
	} {
		if out := m.Mask(in); strings.Contains(out, leak) {
			t.Errorf("%q leaks %q: %s", in, leak, out)
		}
	}
	if out := m.Mask(`GET http://127.0.0.1:21110/v1 ok. 3/4 done`); out != `GET http://127.0.0.1:21110/v1 ok. 3/4 done` {
		t.Fatal(out)
	}
	if out := m.Mask("load /models/x/My Models/a.gguf now, 3.5 s"); out != "load <path> now, 3.5 s" {
		t.Errorf("Unix path with spaces: %q", out)
	}
	if out := m.Mask(`load D:\Mes Modèles\a.gguf now`); out != `load <path> now` {
		t.Fatal(out)
	}
}

func TestMaskHidesTheUserAndThePC(t *testing.T) {
	windows := Masker{Homes: []string{`C:\Users\Zoé Lormont`}, Users: []string{"Zoé Lormont", "Zoé", "Lormont", "al"}, Hosts: []string{"SALON-ZL", "salon-zl.lan"}}
	linux := Masker{Homes: []string{"/srv/people/lormont"}, Users: []string{"lormont"}, Hosts: []string{"salon"}}
	mac := Masker{Homes: []string{"/Users/jdupuis"}, Users: []string{"jdupuis", "Jean Dupuis", "Jean", "Dupuis"}, Hosts: []string{"Jeans-MacBook-Pro.local", "Jeans-MacBook-Pro", "Jean’s MacBook Pro"}}
	plain := Masker{Users: []string{".", "Windows User", "Windows", "User", "debian", "nvidia"}, Hosts: []string{"debian"}}
	for _, c := range []struct {
		id         Masker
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
		{Masker{Users: []string{"home", "serial"}, Hosts: []string{"pc"}}, "/home/x/y PC serial=12", "/<user>/<user>/y <pc> <user>=<serial>"},
		{windows, "00-11-22-aa-bb-cc S-1-5-21-1004336348-1177238915-682003330-1001", "<serial> <serial>"},
		{linux, "/srv/people/lormont/.local/share /home/lormont/x lormont@salon", "<home>/.local/share /home/<user>/x <user>@<pc>"},
		{linux, "0000:03:00.0 luid_0x00000000_0x0000d3b4_phys_0 = 2147483648", "0000:03:00.0 luid_0x00000000_0x0000d3b4_phys_0 = 2147483648"},
		{windows, `C:\Program Files\NVIDIA Corporation\NVSMI\nvidia-smi.exe C:\Windows\System32\nvcuda.dll`, `C:\Program Files\NVIDIA Corporation\NVSMI\nvidia-smi.exe C:\Windows\System32\nvcuda.dll`},
		{mac, "/Users/jdupuis/Library/x /Users/jdupuisard/x Jeans-MacBook-Pro.local Jean’s MacBook Pro", "<home>/Library/x /Users/<user>/x <pc> <pc>"},
		{mac, "Apple M2 Pro, MacBook Pro, MacBookPro18,3, macos-arm64", "Apple M2 Pro, MacBook Pro, MacBookPro18,3, macos-arm64"},
		{mac, "/Users/runner/work/llama.cpp/ggml/src/ggml-metal.m:123: GGML_ASSERT failed", "/Users/<user>/work/llama.cpp/ggml/src/ggml-metal.m:123: GGML_ASSERT failed"},
		{mac, "folder /Volumes/Disque de Jean/llm/x.gguf", "folder <path>"},
		{mac, "/System/Library/Frameworks/Metal.framework /opt/homebrew/bin/x /private/var/folders/ab/c1/T/x", "/System/Library/Frameworks/Metal.framework /opt/homebrew/bin/x <path>"},
		{mac, "Serial Number (system): C02XK0AAJGH5\nHardware UUID: 11111111-2222-3333-4444-555555555555\n\"IOPlatformSerialNumber\" = \"C02XK0AAJGH5\"", "Serial Number (system): <serial>\nHardware UUID: <serial>\n\"IOPlatformSerialNumber\" = <serial>"},
		{Masker{}, "Provisioning UDID: 00008103-000A1B2C3D4E001E", "Provisioning UDID: <serial>"},
		{Masker{}, "score 0.8333333333333334 of 12345678901234567890, 0123456789abcdef0123", "score 0.8333333333333334 of 12345678901234567890, <serial>"},
		{Masker{}, `mkdir E:\Mes essais\LLM perso: Access is denied. mkdir /data/Letters of Zoe: permission denied`, `mkdir <path>: Access is denied. mkdir <path>: permission denied`},
		{Masker{}, `{"a":"/data/Letters of Zoe/llm","b":"E:\\Mes essais\\LLM"} ["C:\Windows\x y" "-m"]`, `{"a":"<path>","b":"<path>"} ["C:\Windows\x y" "-m"]`},
		{Masker{}, `D:\a\llama.cpp\llama.cpp\ggml\src\ggml-vulkan.cpp:12: GGML_ASSERT failed`, `D:\a\llama.cpp\llama.cpp\ggml\src\ggml-vulkan.cpp:12: GGML_ASSERT failed`},
		{Masker{}, "MacBook-Pro-de-Zoe zoes-imac.lan DESKTOP-1A2B3C4", "<pc> <pc> <pc>"},
		{Masker{}, "zoe.lormont+x@example.org wrote", "<email> wrote"},
		{Masker{}, `http://127.0.0.1:21100/#t=ABCDEFGHIJKLMNOPQRSTUV2345 {"token":"ABCDEFGHIJKLMNOPQRSTUV2345"} ABCDEFGHIJKLMNOPQRSTUV2345`, `http://127.0.0.1:21100/#t=<secret> {"token":"<secret>"} <secret>`},
		{Masker{}, "hf_AbCdEfGhIjKlMnOpQr Authorization: Bearer abc.def http://me:pass@proxy:3128", "<secret> Authorization: Bearer <secret> http://<secret>@proxy:3128"},
		{Masker{}, `Get "https://cas-bridge.xethub.hf.co/x?X-Amz-Signature=ab&user_id=12": read tcp 192.168.1.23:52344->140.82.121.3:443`, `Get "https://cas-bridge.xethub.hf.co/x?<query>": read tcp <ip>:52344->140.82.121.3:443`},
	} {
		if got := c.id.Mask(c.text); got != c.want {
			t.Errorf("%q\n gave %q\n want %q", c.text, got, c.want)
		}
	}
}

// The folder of the models is hidden whole, and so are those above it: the report reads them when it does not exist yet.
func TestMaskKnownFolders(t *testing.T) {
	m := Masker{Homes: []string{`C:\Users\zoé`}, Models: []string{`E:\Mes essais\LLM de Zoé`, `C:\Users\zoé\AppData\Local\Omnitalon\models`}, Data: `C:\Users\zoé\AppData\Local\Omnitalon`}
	for in, want := range map[string]string{
		`folder E:\Mes essais\LLM de Zoé`: `folder <models>`,
		`folder E:\Mes essais`:            `folder <path>`,
		`C:\Users\zoé\AppData\Local\Omnitalon\engine.log C:/users/ZOÉ/appdata/local/omnitalon/models/x.gguf`: `<data>\engine.log <models>/x.gguf`,
		`{"folder":"C:\\Users\\zoé\\AppData\\Local\\Omnitalon\\models\\x"}`:                                  `{"folder":"<models>\\x"}`,
	} {
		if got := m.Mask(in); got != want {
			t.Errorf("%q\n gave %q\n want %q", in, got, want)
		}
	}
}
