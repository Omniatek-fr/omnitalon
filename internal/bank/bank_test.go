package bank

import (
	"context"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/Omniatek-fr/omnitalon/internal/guard"
	"github.com/Omniatek-fr/omnitalon/internal/measure"
	"github.com/Omniatek-fr/omnitalon/internal/sandbox"
)

// cacheDir is shared by the tests: compiling CPython is by far their slowest step.
var cacheDir string

func TestMain(m *testing.M) {
	if len(os.Args) == 2 && os.Args[1] == guard.Command {
		os.Exit(guard.Main())
	}
	if len(os.Args) == 2 && os.Args[1] == "sandbox-child" {
		os.Exit(sandbox.ChildMain(os.Stdin, os.Stdout))
	}
	os.Exit(func() int {
		var err error
		if cacheDir, err = os.MkdirTemp("", "omnitalon-cache-"); err != nil {
			panic(err)
		}
		defer os.RemoveAll(cacheDir)
		return m.Run()
	}())
}

func openBox(t *testing.T) *sandbox.Box {
	t.Helper()
	box := sandbox.Open(sandbox.Config{CacheDir: cacheDir})
	t.Cleanup(func() { box.Close() })
	return box
}

func examples(t *testing.T) (fs.FS, settings, []string) {
	t.Helper()
	set, err := loadSettings(dataFS())
	if err != nil {
		t.Fatal(err)
	}
	data := os.DirFS("testdata")
	names, err := fs.Glob(data, "*.toml")
	if err != nil || len(names) == 0 {
		t.Fatal(names, err)
	}
	return data, set, names
}

// The questions of the program: every check on each of them and, once bank.toml says complete, the counts.
func TestBank(t *testing.T) {
	if _, err := Load(); err != nil {
		t.Fatal(err)
	}
	set, _ := loadSettings(dataFS())
	if set.Complete {
		problems, err := CheckCounts()
		if err != nil {
			t.Error(err)
		}
		for _, p := range problems {
			t.Error(p)
		}
	}
	for _, need := range []string{measure.Chat, measure.Documents, measure.Code, measure.Tools, measure.Reason} {
		if _, ok := set.Needs[need]; !ok || len(set.Needs) != 5 {
			t.Errorf("bank.toml has no need %q, or others", need)
		}
	}
	if testing.Short() {
		t.Skip("the answers are not scored")
	}
	rep, err := Check(context.Background(), openBox(t))
	if err != nil {
		t.Error(err)
	}
	for _, p := range rep.Problems {
		t.Error(p)
	}
}

// The examples cover every type of check, and docs/bank.md shows them as they are here.
func TestExamples(t *testing.T) {
	data, set, names := examples(t)
	questions, problems := loadFiles(data, names, set)
	types := map[string]bool{}
	for _, q := range questions {
		types[strings.Split(checkType(q.FR.Check), "/")[0]] = true
	}
	if len(types) != 10 {
		t.Errorf("types of check in the examples: %v", types)
	}
	rep, err := check(context.Background(), openBox(t), questions, set)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range append(problems, rep.Problems...) {
		t.Error(p)
	}

	all := ""
	for _, name := range names {
		raw, _ := fs.ReadFile(data, name)
		all += string(raw)
	}
	guide, err := os.ReadFile(filepath.Join("..", "..", "docs", "bank.md"))
	if err != nil {
		t.Fatal(err)
	}
	blocks := strings.Split(string(guide), "````toml\n[[question]]\n")
	if len(blocks) < 11 {
		t.Errorf("%d examples in docs/bank.md", len(blocks)-1)
	}
	for _, block := range blocks[1:] {
		id, _, _ := strings.Cut(block, "\n")
		if !strings.Contains(all, block[:strings.Index(block, "\n````\n")]) {
			t.Errorf("docs/bank.md: the example with %s is not the one of testdata", id)
		}
	}
}

func TestMistakes(t *testing.T) {
	data, set, _ := examples(t)
	box := openBox(t)
	for _, c := range []struct{ file, old, new, want string }{
		// Found by the loading.
		{"reasoning-01.toml", "canary = ", "marker = ", "unknown key marker"},
		{"reasoning-01.toml", "canary GUID 05", "canary GUID 06", "the text of bank.toml"},
		{"reasoning-01.toml", "level = \"hard\"", "levl = \"hard\"", `unknown field "levl"`},
		{"reasoning-01.toml", "good = [\"ANSWER: 46,87 €\"]", "goods = [\"ANSWER: 46,87 €\"]", `unknown field "goods"`},
		{"reasoning-01.toml", "reasoning.91", "reasoning.90", "already in"},
		{"reasoning-01.toml", "reasoning.91", "code.91", "must begin with"},
		{"reasoning-01.toml", "[question.en.check]", "[question.fr.wrongcheck]", "unknown field"},
		{"extraction-01.toml", `date = "2027-06-12"`, `date = 2027-06-12`, "between quotes"},
		{"long_context-01.toml", "example-workshop", "nowhere", "documents/nowhere."},
		// Found by reading.
		{"reasoning-01.toml", "answer = 46.87", "answer = 46.875", "more than two decimals"},
		{"reasoning-01.toml", "answer = 46.87", "answer = 46.87\ntolerance = 1", `unknown field "tolerance"`},
		{"reasoning-01.toml", "answer = 46.87", "answer = 46.87\naccept = []", "has no field accept"},
		{"reasoning-01.toml", "ANSWER: 46,87\n", "Donc 46,87.\n", "last line of the reference"},
		{"reasoning-01.toml", "ANSWER: 41,01\n", "Donc 41,01.\n", "wrong 1: its last line"},
		{"knowledge-01.toml", `answer = "D"`, `answer = "F"`, "not one of the options"},
		{"knowledge-01.toml", "E) Elle est au nord, bas sur l'horizon.\n", "", "4 options"},
		{"knowledge-01.toml", `cause = "missing"`, `cause = "absent"`, "unknown cause"},
		{"summary-01.toml", "en 60 mots au plus", "en peu de mots", "limit of 60 words"},
		{"instructions-01.toml", "quatre phrases", "quelques phrases", "the 4 of the rule sentences"},
		{"instructions-01.toml", `kind = "no_markdown"`, `kind = "no_emoji"`, `unknown rule "no_emoji"`},
		{"code-01.toml", "une fonction `longest_gap(shifts)`", "une fonction", "which the prompt does not name"},
		{"tools-01.toml", `{ name = "find_contact", args = { name = "Martin" } }`, `{ name = "find_contact", args = { who = "Martin" } }`, "has no argument who"},
		{"conversation-01.toml", `role = "assistant"`, `role = "user"`, "message 2 must be of the role assistant"},
		// Found by running.
		{"knowledge-01.toml", `'physique', '1903'`, `'physique', '19(03'`, "missing ), unterminated subpattern"},
		{"knowledge-01.toml", `'physique', '1903'`, `'physique', '(?:1903)?'`, "accepts an empty text"},
		{"reasoning-01.toml", "answer = 46.87", "answer = 41.01", "fr: reference is refused"},
		{"reasoning-01.toml", "ANSWER: 41,01", "ANSWER: 46,87 euros", "wrong 1 is accepted"},
		{"reasoning-01.toml", "ANSWER: 41,01", "ANSWER: je ne sais pas", "fails on its form"},
		{"extraction-01.toml", `cause = ".total"`, `cause = ".date"`, "does not fail for the cause .date"},
		{"extraction-01.toml", `"telephone": null}` + "\n\"\"\"\ncause = \".total\"", `"telephone": null` + "\n\"\"\"\ncause = \".total\"", "fails on its form"},
		{"knowledge-01.toml", `cause = "forbidden"`, `cause = "missing"`, "does not fail for the cause missing"},
		{"code-01.toml", "    gaps.append(", "    gapes.append(", "must fail on an assert, not on: NameError"},
		{"data-01.toml", "LEFT JOIN loans l ON l.member_id = m.id\nGROUP", "LEFT JOIN loan l ON l.member_id = m.id\nGROUP", "fails on its form, not on its content: SQL error"},
		{"data-01.toml", "ORDER BY longest DESC, name\n\"\"\"", "ORDER BY longest DESC\n\"\"\"", "the same place in the order"},
		{"data-01.toml", "FROM members m\n", "FROM (SELECT * FROM members WHERE id > 9) m\n", "gives no row"},
		{"tools-01.toml", `when = { day = "2027-03-10" }`, `when = { day = "2027-03-11" }`, "no result for the call find_slots"},
	} {
		raw, _ := fs.ReadFile(data, c.file)
		if c.want == "no result for the call find_slots" { // a result without a condition hides the fault
			raw = []byte(strings.ReplaceAll(string(raw), `  { name = "find_slots", result = '{"slots": []}' },`+"\n", ""))
		}
		text := strings.Replace(string(raw), c.old, c.new, 1)
		if text == string(raw) {
			t.Errorf("%s: %q is not there", c.file, c.old)
			continue
		}
		files := fstest.MapFS{c.file: {Data: []byte(text)}}
		for _, lang := range []string{"fr", "en"} {
			name := "documents/example-workshop." + lang + ".md"
			doc, _ := fs.ReadFile(data, name)
			files[name] = &fstest.MapFile{Data: doc}
		}
		questions, problems := loadFiles(files, []string{c.file}, set)
		rep, err := check(context.Background(), box, questions, set)
		if err != nil {
			t.Fatal(err)
		}
		problems = append(problems, rep.Problems...)
		if !slices.ContainsFunc(problems, func(p Problem) bool { return strings.Contains(p.String(), c.want) }) {
			t.Errorf("%s, %q for %q: %v, want %q", c.file, c.new, c.old, problems, c.want)
		}
	}
}

func TestCounts(t *testing.T) {
	b, set, problems, err := loadAll()
	if err != nil || len(problems) > 0 {
		t.Fatal(problems, err)
	}
	if len(b.Questions) != 236 {
		t.Errorf("%d questions", len(b.Questions))
	}
	if problems := checkCounts(b, set, nil); len(problems) > 0 {
		t.Fatal(problems)
	}

	at := func(id string) int { return slices.IndexFunc(b.Questions, func(q Question) bool { return q.ID == id }) }
	b.Questions[at("summary.boiler-visit-report")].Level = "hard"
	b.Questions = slices.Delete(b.Questions, at("code.tip-jar-split"), at("code.tip-jar-split")+1)
	got := ""
	for _, p := range checkCounts(b, set, []string{"documents/lost.fr.md"}) {
		got += p.String() + "\n"
	}
	for _, want := range []string{"family code has 35", "need code has 59", "asks for code.tip-jar-split, which does not exist",
		"triage of chat asks for summary.boiler-visit-report, which is hard", "no question uses documents/lost.fr.md"} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in\n%s", want, got)
		}
	}
}

// What a model receives.
func TestQuestion(t *testing.T) {
	data, set, names := examples(t)
	questions, _ := loadFiles(data, names, set)
	b := &Bank{needs: set.Needs, Questions: questions}
	contents := func(id, lang string) (out []string) {
		q, ok := b.Get(id)
		messages, err := q.Messages(lang)
		if !ok || err != nil {
			t.Fatal(id, ok, err)
		}
		for _, raw := range messages {
			var m Message
			if err := json.Unmarshal(raw, &m); err != nil {
				t.Fatal(err)
			}
			out = append(out, m.Role+": "+m.Content)
		}
		return out
	}

	long := contents("long_context.90", "fr")
	if len(long) != 1 || !strings.HasPrefix(long[0], "user: <document>\n# Cahier") || strings.Contains(long[0], "canary") ||
		!strings.HasSuffix(long[0], "en compte ?\n\nLa dernière ligne de la réponse doit avoir cette forme : `ANSWER: <nombre>` (le nombre seul). Écris-la dès que tu as le résultat : une réponse trop longue est coupée.") {
		t.Errorf("long context: %q", long)
	}
	talk := contents("conversation.90", "en")
	if len(talk) != 5 || !strings.HasPrefix(talk[1], "assistant: ") || strings.Contains(talk[2], "ANSWER") || !strings.Contains(talk[4], "(the number alone).") {
		t.Errorf("conversation: %q", talk)
	}
	if got := contents("tools.90", "en"); len(got) != 2 || !strings.HasPrefix(got[0], "system: ") || strings.Contains(got[1], "ANSWER") {
		t.Errorf("tools: %q", got)
	}

	q, _ := b.Get("tools.90")
	var tool struct {
		Type     string
		Function struct {
			Name       string
			Parameters struct {
				Type       string
				Required   []string
				Properties map[string]any
			}
		}
	}
	if tools := q.Tools("fr"); len(tools) != 3 || json.Unmarshal(tools[0], &tool) != nil || tool.Type != "function" ||
		tool.Function.Name != "find_slots" || tool.Function.Parameters.Required[0] != "day" || tool.Function.Parameters.Properties["day"] == nil {
		t.Errorf("tools: %+v", tool)
	}
	if results := q.Results("fr"); len(results) != 4 || results[0].When["day"] != "2027-03-09" || q.MaxSteps() != 6 {
		t.Errorf("results: %+v", results)
	}
	if q.MaxTokens(false) != 1024 || q.MaxTokens(true) != 8192 {
		t.Error("tokens", q.MaxTokens(false), q.MaxTokens(true))
	}
	if _, err := q.Messages("es"); err == nil {
		t.Error("Spanish was accepted")
	}
	if n := len(b.ForNeed("reason")); n != 4 {
		t.Errorf("%d questions to reason", n)
	}

	fr, en := b.Fingerprint("fr"), b.Fingerprint("en")
	b.Questions[0].FR.Title = "Autre titre"
	if len(fr) != 12 || fr == en || b.Fingerprint("fr") != fr {
		t.Errorf("fingerprints %s %s", fr, en)
	}
	b.Questions[0].FR.Prompt += " Oui."
	if b.Fingerprint("fr") == fr || b.Fingerprint("en") != en {
		t.Error("the fingerprint does not follow the prompt of its language")
	}
}

// What a person reads in the same way must be judged in the same way.
func TestPlain(t *testing.T) {
	for _, c := range []struct{ check, answer, want string }{
		{`{"type":"choice"}`, "C", "ANSWER: C"},
		{`{"type":"choice"}`, "**b)** Le trombone\n", "ANSWER: b"},
		{`{"type":"choice"}`, "A brass tap", "A brass tap"},
		{`{"type":"choice"}`, "A) Copper\nB) Steel", "A) Copper\nB) Steel"},
		{`{"type":"summary"}`, "-The room is cold.\n-5 °C", "- The room is cold.\n-5 °C"},
		{`{"type":"tools","expect":"ask"}`, "I need to know what time you would like.", "I need to know what time you would like. ?"},
		{`{"type":"tools","expect":"ask"}`, "It is booked for 9:00.", "It is booked for 9:00."},
		{`{"type":"tools","expect":"call"}`, "I need to know the time.", "I need to know the time."},
	} {
		answer, _ := json.Marshal(c.answer)
		tools := strings.Contains(c.check, "tools")
		if tools {
			answer = episode([]Turn{{Content: c.answer}})
		}
		got := plain(json.RawMessage(c.check), answer)
		var text string
		var turns []Turn
		if tools && json.Unmarshal(got, &turns) == nil && len(turns) == 1 {
			text = turns[0].Content
		} else {
			json.Unmarshal(got, &text)
		}
		if text != c.want {
			t.Errorf("%s, %q: %q, want %q", c.check, c.answer, text, c.want)
		}
	}
}
