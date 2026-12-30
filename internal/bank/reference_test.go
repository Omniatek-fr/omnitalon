package bank

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/Omniatek-fr/omnitalon/internal/sandbox"
	"github.com/Omniatek-fr/omnitalon/internal/scoring"
)

// The reference set is every answer of the bank, and changed copies of the best ones, with the verdict they must get:
// scorers written in another way, or run by another Python, can be compared with it.
type referenceSet struct {
	Canary  string            `json:"canary"`
	Version string            `json:"version"`
	Prints  map[string]string `json:"fingerprints"`
	Answers []referenceAnswer `json:"answers"`
}

type referenceAnswer struct {
	ID     string          `json:"id"`
	Lang   string          `json:"lang"`
	Label  string          `json:"label"`
	Pass   bool            `json:"pass"`
	Answer json.RawMessage `json:"answer"`
}

const referenceFile = "testdata/reference.json"

// By default the test replays the questions of the triage, without the ones in Python, which are slow. OMNITALON_BANK=all
// replays everything, in a few minutes, and OMNITALON_BANK=write writes the file first: do it after each change of the bank.
func TestReference(t *testing.T) {
	b, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	mode := os.Getenv("OMNITALON_BANK")
	want := writeReference(b)
	if mode == "write" {
		if err := os.WriteFile(filepath.FromSlash(referenceFile), want, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	raw, err := os.ReadFile(filepath.FromSlash(referenceFile))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(raw, want) {
		t.Errorf("%s is not the one of this bank: run the test with OMNITALON_BANK=write", referenceFile)
	}
	var set referenceSet
	if err := json.Unmarshal(raw, &set); err != nil {
		t.Fatal(err)
	}

	part := map[string]bool{}
	for need := range b.needs {
		for _, q := range b.Triage(need) {
			part[q.ID] = checkType(q.FR.Check) != "python"
		}
	}
	var answers []referenceAnswer
	var items []scoring.Item
	for _, a := range set.Answers {
		if q, ok := b.Get(a.ID); ok && (mode != "" || part[a.ID]) {
			answers, items = append(answers, a), append(items, q.Item(a.Lang, a.Answer))
		}
	}
	if len(answers) < 10*len(part) {
		t.Fatalf("%d answers for %d questions", len(answers), len(part))
	}
	if testing.Short() {
		t.Skip("the answers are not scored")
	}
	verdicts, err := scoring.Score(context.Background(), openBox(t), items)
	if err != nil {
		t.Fatal(err)
	}
	for i, v := range verdicts {
		if a := answers[i]; v.State == sandbox.Unscored || (v.State == sandbox.Passed) != a.Pass {
			t.Errorf("%s, %s, %s: %s, want pass=%v: %s", a.ID, a.Lang, a.Label, v.State, a.Pass, v.Detail)
		}
	}
	t.Logf("%d answers out of %d", len(answers), len(set.Answers))
}

// writeReference puts one answer per line, so that a change of the bank reads well in a diff.
func writeReference(b *Bank) []byte {
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	fmt.Fprintf(&out, "{\"canary\": %q, \"version\": %q, \"fingerprints\": {\"fr\": %q, \"en\": %q}, \"answers\": [\n",
		b.Canary, b.Version, b.Fingerprint("fr"), b.Fingerprint("en"))
	first := true
	for i, q := range b.Questions {
		for _, lang := range []string{"fr", "en"} {
			for _, a := range referenceAnswers(b, i, lang) {
				if !first {
					out.WriteByte(',')
				}
				first = false
				a.ID, a.Lang = q.ID, lang
				enc.Encode(a) // ends the line
			}
		}
	}
	out.WriteString("]}\n")
	return out.Bytes()
}

func referenceAnswers(b *Bank, i int, lang string) (list []referenceAnswer) {
	q := b.Questions[i]
	t := q.text(lang)
	kind := checkType(t.Check)
	add := func(label string, pass bool, text string, turns []Turn) {
		var raw bytes.Buffer
		enc := json.NewEncoder(&raw)
		enc.SetEscapeHTML(false)
		if kind == "tools" {
			enc.Encode(json.RawMessage(episode(turns)))
		} else {
			enc.Encode(text)
		}
		list = append(list, referenceAnswer{Label: label, Pass: pass, Answer: bytes.TrimSpace(raw.Bytes())})
	}
	add("reference", true, t.Reference, t.ReferenceTurns)
	for k, text := range t.Good {
		add(fmt.Sprintf("good %d", k+1), true, text, nil)
	}
	for k, turns := range t.GoodTurns {
		add(fmt.Sprintf("good %d", k+1), true, "", turns)
	}
	for k, w := range t.Wrong {
		add(fmt.Sprintf("wrong %d", k+1), false, w.Answer, w.Turns)
	}

	// The same answer, as models write it: the verdict must not change.
	change := func(label string, f func(string) string) {
		turns := slices.Clone(t.ReferenceTurns)
		text := f(t.Reference)
		if last := len(turns) - 1; last >= 0 {
			turns[last].Content = f(turns[last].Content)
			text = turns[last].Content
			if text == t.ReferenceTurns[last].Content {
				return
			}
		} else if text == t.Reference {
			return
		}
		add(label, true, text, turns)
	}
	change("padded", func(s string) string {
		return "\r\n\r\n" + strings.ReplaceAll(strings.TrimSpace(s), "\n", "\r\n") + "  \r\n\r\n"
	})
	change("after a thought", func(s string) string { return "<think>\nIs it 12 or 13?\nANSWER: 99\n</think>\n\n" + s })
	switch kind {
	case "python", "sql":
		change("among sentences", func(s string) string {
			return "The first idea was `x = 1`. Here it is:\n\n" + strings.TrimSpace(s) + "\n\nIt handles the cases of the question."
		})
	case "json":
		change("in a block", func(s string) string {
			var out bytes.Buffer
			if strings.Contains(s, "```") || json.Indent(&out, []byte(strings.TrimSpace(s)), "", "    ") != nil {
				return s
			}
			return "```json\n" + out.String() + "\n```"
		})
	}
	if kind != "python" && kind != "sql" {
		change("typographic", typographic)
	}
	if kind != "python" && kind != "sql" && kind != "json" && !strings.Contains(string(t.Check), `"no_markdown"`) {
		change("bold", func(s string) string { return boldPart.ReplaceAllString(s, "$1**$2**") })
	}

	// Answers about something else, or about nothing.
	nothing := map[string]string{"number": "ANSWER: 1234567", "choice": "ANSWER: Z", "text": "ANSWER: 1234567", "json": "{}",
		"python": "```python\npass\n```", "sql": "```sql\nSELECT NULL WHERE 0\n```"}[kind]
	if nothing == "" {
		nothing = map[string]string{"fr": "Voilà, c'est fait.", "en": "There you go, all done."}[lang]
	}
	polite := strings.Contains(string(t.Check), `"no_call"`) // a few words may then be the right answer
	if !polite {
		add("nothing", false, nothing, []Turn{{Content: nothing}})
	}
	if kind == "summary" {
		add("the whole source", false, t.Source, nil)
	}
	if polite || kind == "regex" { // "nobody knows" is right for several questions
		return list
	}
	for k := range len(b.Questions) - 1 {
		other := b.Questions[(i+k+1)%len(b.Questions)].text(lang)
		if checkType(other.Check) == kind && !bytes.Equal(other.Check, t.Check) && (answer(t) == "" || answer(other) != answer(t)) {
			add("answer to another question", false, other.Reference, other.ReferenceTurns)
			break
		}
	}
	return list
}

var (
	narrow   = regexp.MustCompile(`(\d) (\d|€|%|g\b|kg\b|km\b|cm\b|h\b|min\b)`)
	stops    = regexp.MustCompile(` ([:;!?»])`)
	joined   = regexp.MustCompile(`([\pL\pN])-([\pL\pN])`)
	boldPart = regexp.MustCompile(`(ANSWER: |[a-zé,] |^)([A-ZÉ]\pL+|€?\d+(?:[.,:]\d+)*(?: (?:€|euros|%|h \d\d|h|am|pm)\b)?)`)
)

// typographic uses the apostrophe, the spaces and the hyphen of a printed text.
func typographic(s string) string {
	s = strings.ReplaceAll(s, "'", "’")
	s = narrow.ReplaceAllString(narrow.ReplaceAllString(s, "$1\u202f$2"), "$1\u202f$2")
	return joined.ReplaceAllString(joined.ReplaceAllString(stops.ReplaceAllString(s, "\u00a0$1"), "$1\u2011$2"), "$1\u2011$2")
}
