package scoring

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Omniatek-fr/omnitalon/internal/guard"
	"github.com/Omniatek-fr/omnitalon/internal/sandbox"
)

// cacheDir is shared by the tests: compiling CPython is by far their slowest step.
var cacheDir string

func TestMain(m *testing.M) {
	if len(os.Args) == 2 && os.Args[1] == guard.Command {
		os.Exit(guard.Main())
	}
	if len(os.Args) == 2 && os.Args[1] == "sandbox-child" {
		os.Exit(sandbox.ChildMain(mortal(os.Stdin), os.Stdout))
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

const (
	killFile = "kill-the-child" // in the working folder of the child
	killText = "end the child here"
	brackets = "[[[[[[[["
)

// mortal ends the child, once, when it must score alone an answer that holds killText.
func mortal(in io.Reader) io.Reader {
	if _, err := os.Stat(killFile); err != nil {
		return in
	}
	out, w := io.Pipe()
	go func() {
		for lines := bufio.NewReader(in); ; {
			line, err := lines.ReadBytes('\n')
			var req struct{ Stdin []byte }
			json.Unmarshal(line, &req)
			if bytes.Contains(req.Stdin, []byte(killText)) && !bytes.Contains(req.Stdin, []byte(brackets)) {
				os.Remove(killFile)
				os.Exit(1)
			}
			w.Write(line)
			if err != nil {
				w.CloseWithError(err)
				return
			}
		}
	}()
	return out
}

func openBox(t *testing.T) *sandbox.Box {
	t.Helper()
	box := sandbox.Open(sandbox.Config{CacheDir: cacheDir})
	t.Cleanup(func() { box.Close() })
	return box
}

func item(id, check, answer string) Item {
	text, _ := json.Marshal(answer)
	return Item{ID: id, Category: "c", Task: json.RawMessage(`{"id":"` + id + `","prompt":"?","check":` + check + `}`), Answer: text}
}

const (
	pythonCheck = `{"type":"python","tests":"assert twice(4) == 8"}`
	sqlCheck    = `{"type":"sql","setup":"create table p(n,c); insert into p values('é',1.5),('b',null)","reference":"select n, c from p"}`
)

func smallSet() []Item {
	number, choice := `{"type":"number","answer":12.5}`, `{"type":"choice","answer":"B"}`
	object := `{"type":"json","expect":{"city":"Metz","year":1999}}`
	return []Item{
		item("number", number, "It is so.\nANSWER: 12,5"),
		item("number", number, "ANSWER: 13"),
		item("choice", choice, "ANSWER: (b)"),
		item("choice", choice, "ANSWER: A"),
		item("json", object, "```json\n{\"year\": \"1999\", \"city\": \"metz\"}\n```"),
		item("json", object, `{"city": "Metz"}`),
		item("python", pythonCheck, "```python\ndef twice(x):\n    return 2 * x\n```"),
		item("python", pythonCheck, "```python\ndef twice(x):\n    return x\n```"),
		item("sql", sqlCheck, "```sql\nselect n, c from p order by n desc;\n```"),
		item("sql", sqlCheck, "```sql\nselect n, 1e999 from p\n```"),
	}
}

func TestScoreSmallSet(t *testing.T) {
	items, box := smallSet(), openBox(t)
	verdicts, err := Score(context.Background(), box, items)
	if err != nil || len(verdicts) != len(items) {
		t.Fatalf("%d verdicts, %v", len(verdicts), err)
	}
	partial := []float64{1, 0, 1, 0, 1, 0.5, 1, 0, 1, 0}
	for i, v := range verdicts {
		want := sandbox.Passed
		if i%2 == 1 {
			want = sandbox.Failed
		}
		if v.ID != items[i].ID || v.State != want || v.Partial == nil || *v.Partial != partial[i] || v.Detail == "" {
			t.Errorf("answer %d: %+v, want %s %v", i, v, want, partial[i])
		}
	}

	cats := map[string]string{"number": "a", "choice": "a", "json": "b", "python": "b", "sql": "b", "broken": "c"}
	lo, hi, err := Interval(context.Background(), box, verdicts, cats)
	if err != nil || lo != 0.5 || hi != 0.5 { // each question passed once out of two
		t.Errorf("interval %v %v %v", lo, hi, err)
	}
	lo, hi, err = Interval(context.Background(), box, append(verdicts, Verdict{ID: "broken", State: sandbox.Unscored}), cats)
	if err != nil || lo != 0.5 || hi != 0.5 {
		t.Errorf("an unscored answer changed the interval: %v %v %v", lo, hi, err)
	}
}

// The cases are numbers of questions: right for both, for a only, for b only, for none.
func TestPaired(t *testing.T) {
	box := openBox(t)
	for _, c := range []struct {
		both, onlyA, onlyB, none int
		want                     Pair
	}{
		{48, 6, 3, 3, Pair{0.05, -0.05, 0.15, 60, false}},
		{51, 3, 0, 6, Pair{0.05, 0, 0.117, 60, false}},
		{51, 4, 0, 5, Pair{0.067, 0.017, 0.133, 60, true}},
		{51, 5, 0, 4, Pair{0.083, 0.017, 0.167, 60, true}},
		{48, 6, 0, 6, Pair{0.1, 0.033, 0.183, 60, true}},
		{46, 10, 2, 2, Pair{0.133, 0.017, 0.25, 60, true}},
		{44, 8, 2, 6, Pair{0.1, 0, 0.2, 60, false}},
		{42, 9, 3, 6, Pair{0.1, 0, 0.217, 60, false}},
		{42, 3, 6, 9, Pair{-0.05, -0.15, 0.05, 60, false}},
		{51, 0, 0, 9, Pair{0, 0, 0, 60, false}},
		{0, 0, 0, 0, Pair{}},
	} {
		var a, b []Verdict
		add := func(n int, sa, sb sandbox.State) {
			for range n {
				id := fmt.Sprintf("q%02d", len(a))
				a, b = append(a, Verdict{ID: id, State: sa}), append(b, Verdict{ID: id, State: sb})
			}
		}
		add(c.both, sandbox.Passed, sandbox.Passed)
		add(c.onlyA, sandbox.Passed, sandbox.Failed)
		add(c.onlyB, sandbox.TimedOut, sandbox.Passed)
		add(c.none, sandbox.Failed, sandbox.Failed)
		add(2, sandbox.Unscored, sandbox.Passed) // scored on one side only: ignored
		got, err := Paired(context.Background(), box, a, b)
		if err != nil || got != c.want {
			t.Errorf("%d/%d/%d/%d: %+v %v, want %+v", c.both, c.onlyA, c.onlyB, c.none, got, err, c.want)
		}
	}
}

// OMNITALON_REF is the folder of a reference set that is not provided, with its scores.
func TestSameAsReference(t *testing.T) {
	dir := os.Getenv("OMNITALON_REF")
	if dir == "" {
		t.Skip("OMNITALON_REF is not set")
	}
	type expectation struct {
		ID      string  `json:"id"`
		N       int     `json:"n"`
		Pass    bool    `json:"pass"`
		Partial float64 `json:"partial"`
		Detail  string  `json:"detail"`
	}
	items := readLines[Item](t, filepath.Join(dir, "items.jsonl"))
	expected := readLines[expectation](t, filepath.Join(dir, "expected.jsonl"))
	if len(items) == 0 || len(items) != len(expected) {
		t.Fatalf("%d items, %d expected scores", len(items), len(expected))
	}

	box := openBox(t)
	begin := time.Now()
	verdicts, err := Score(context.Background(), box, items)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%d answers scored in %v", len(items), time.Since(begin))
	counts := map[string]int{}
	cats := map[string]string{}
	for i, want := range expected {
		var task struct {
			Check struct{ Type string }
		}
		if err := json.Unmarshal(items[i].Task, &task); err != nil {
			t.Fatal(err)
		}
		kind, got := task.Check.Type, verdicts[i]
		counts[kind]++
		cats[want.ID] = items[i].Category
		same := got.ID == want.ID && got.State != sandbox.Unscored && (got.State == sandbox.Passed) == want.Pass
		if kind != "python" && kind != "sql" {
			same = same && *got.Partial == want.Partial && got.Detail == want.Detail
		}
		if !same { // no text of the private set in the log
			t.Errorf("%s %s, answer %d: %s, want pass=%v", kind, want.ID, want.N, got.State, want.Pass)
		}
	}
	t.Log(counts)
	if python, sql := counts["python"], counts["sql"]; python != 90 || sql != 101 || len(items)-python-sql != 1500 {
		t.Errorf("the reference set has changed: %v", counts)
	}

	var want [2]float64
	data, err := os.ReadFile(filepath.Join(dir, "interval.json"))
	if err == nil {
		err = json.Unmarshal(data, &want)
	}
	if err != nil {
		t.Fatal(err)
	}
	begin = time.Now()
	lo, hi, err := Interval(context.Background(), box, verdicts, cats)
	if err != nil || math.Abs(lo-want[0]) > 1e-12 || math.Abs(hi-want[1]) > 1e-12 {
		t.Errorf("interval %v %v %v, want %v", lo, hi, err, want)
	}
	t.Logf("interval in %v", time.Since(begin))
}

func readLines[T any](t *testing.T, path string) []T {
	t.Helper()
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	var out []T
	lines := json.NewDecoder(bufio.NewReader(file))
	for lines.More() {
		var v T
		if err := lines.Decode(&v); err != nil {
			t.Fatal(err)
		}
		out = append(out, v)
	}
	return out
}

func TestBrokenSandboxIsUnscored(t *testing.T) {
	unscored := func(box *sandbox.Box) {
		t.Helper()
		defer box.Close()
		verdicts, err := Score(context.Background(), box, smallSet())
		if err != nil {
			t.Fatal(err)
		}
		for _, v := range verdicts {
			if v.State != sandbox.Unscored || v.Partial != nil || v.Detail == "" {
				t.Errorf("%+v", v)
			}
		}
	}
	unscored(sandbox.Open(sandbox.Config{Exe: filepath.Join(t.TempDir(), "missing")}))

	old := kernelFiles
	kernelFiles = map[string][]byte{"kernel.py": []byte("raise SystemExit(1)")} // even the probe fails
	defer func() { kernelFiles = old }()
	unscored(openBox(t))
}

func TestNoMemoryIsUnscored(t *testing.T) {
	old := kernelFiles
	defer func() { kernelFiles = old }()
	kernelFiles = maps.Clone(old)
	kernelFiles["scoring.py"] = append(slices.Clone(old["scoring.py"]), "\ndef score(task, answer): raise MemoryError\n"...)
	verdicts, err := Score(context.Background(), openBox(t), smallSet()[:1])
	if err != nil || verdicts[0].State != sandbox.Unscored || verdicts[0].Detail == "" {
		t.Errorf("%+v %v", verdicts, err)
	}
}

const oneCheck = `{"type":"number","answer":1}`

// A scorer needs hours for this one.
func slowItem() Item { return item("slow", oneCheck, "x"+strings.Repeat("\n", 5000)+"x") }

// The interpreter runs out of stack on this one.
func bracketsItem() Item {
	return item("brackets", `{"type":"json","expect":{"a":1}}`, "```json\n"+strings.Repeat("[", 200_000)+strings.Repeat("]", 200_000)+"\n```")
}

// The child may be killed from outside, by an antivirus for example: the answer being scored is not at fault.
func TestKilledChildIsNotTheAnswersFault(t *testing.T) {
	t.Chdir(t.TempDir()) // the child starts here
	if err := os.WriteFile(killFile, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	verdicts, err := Score(context.Background(), openBox(t), []Item{bracketsItem(), item("good", oneCheck, killText+"\nANSWER: 1")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(killFile); err == nil {
		t.Error("the child was not killed")
	}
	if verdicts[0].State != sandbox.Failed || verdicts[1].State != sandbox.Passed {
		t.Errorf("%+v", verdicts)
	}
}

// An answer that stops the scorers fails, and the others of its batch keep their scores.
func TestBadAnswerIsAlone(t *testing.T) {
	defer func(batch, alone time.Duration) { batchTimeout, aloneTimeout = batch, alone }(batchTimeout, aloneTimeout)
	batchTimeout, aloneTimeout = 5*time.Second, 5*time.Second

	digits := item("digits", `{"type":"tools","calls":[{"name":"f"}]}`, "")
	digits.Answer = json.RawMessage(`[{"tool_calls":[{"name":"f","args":{"n":` + strings.Repeat("9", 5000) + `}}],"content":""}]`)
	small := smallSet()
	items := []Item{
		small[0], digits, small[1], slowItem(), small[2],
		bracketsItem(),
		item("expansion", pythonCheck, strings.Repeat("\x7f", 1_000_000)),
		small[3],
	}
	for range groupItems { // more than one group
		items = append(items, small[0])
	}
	verdicts, err := Score(context.Background(), openBox(t), items)
	if err != nil {
		t.Fatal(err)
	}
	for i, v := range verdicts {
		want := sandbox.Failed
		if i == 0 || i == 4 || i > 7 {
			want = sandbox.Passed
		}
		if v.State != want || v.Partial == nil || v.Detail == "" {
			t.Errorf("%s: %s %.200s, want %s", v.ID, v.State, v.Detail, want)
		}
	}
}

func TestSlowAnswersHaveABudget(t *testing.T) {
	defer func(batch, alone, budget time.Duration) {
		batchTimeout, aloneTimeout, retryBudget = batch, alone, budget
	}(batchTimeout, aloneTimeout, retryBudget)
	batchTimeout, aloneTimeout, retryBudget = 5*time.Second, 5*time.Second, time.Second // spent by the first try
	verdicts, err := Score(context.Background(), openBox(t), []Item{slowItem(), smallSet()[0]})
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range verdicts {
		if v.State != sandbox.Unscored || !strings.Contains(v.Detail, errBudget.Error()) {
			t.Errorf("%+v", v)
		}
	}
}
