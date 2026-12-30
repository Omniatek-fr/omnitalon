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
var who = Masker{User: "alice", Host: "BOX-7", Home: `C:\Users\alice smith`, Paths: []string{`D:\Mes modèles`}}

func TestMaskHidesNamesPathsAndSerials(t *testing.T) {
	in := strings.Join([]string{
		`file D:\Mes modèles\sub\q4.gguf loaded`,
		`d:/mes modèles/q4.gguf`,
		`home C:\Users\alice smith\AppData\Local\omnitalon\x.log`,
		`other E:\stuff\a.bin and \\nas\share\b and /home/bob/c and /mnt/disk/d`,
		`user alice on BOX-7, alice_x stays, Alice.`,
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
	for _, keep := range []string{"<models>", "<home>", "<user> on <pc>", "alice_x stays", "<user>.", "0000:03:00.0 stays", "Serial Number: <serial>"} {
		if !strings.Contains(out, keep) {
			t.Errorf("%q missing:\n%s", keep, out)
		}
	}
}

func TestMaskLeavesShortOrEmptyNamesAlone(t *testing.T) {
	m := Masker{User: "a", Host: ""}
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
	m := Masker{User: "alice", Name: "Alice Martin", Host: "BOX-7"}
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
