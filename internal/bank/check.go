package bank

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/Omniatek-fr/omnitalon/internal/sandbox"
	"github.com/Omniatek-fr/omnitalon/internal/scoring"
)

// Report is the result of a check.
type Report struct {
	Questions int
	Answers   int // scored
	Problems  []Problem
}

// Check runs every check on the questions of the bank inside the program.
func Check(ctx context.Context, b *sandbox.Box) (Report, error) {
	bank, set, problems, err := loadAll()
	if err != nil {
		return Report{}, err
	}
	rep, err := check(ctx, b, bank.Questions, set)
	rep.Problems = append(problems, rep.Problems...)
	return rep, err
}

// CheckFiles does the same on files of the disk, each beside its documents folder. The other files are not read.
func CheckFiles(ctx context.Context, b *sandbox.Box, files []string) (Report, error) {
	set, err := loadSettings(dataFS())
	if err != nil {
		return Report{}, err
	}
	folders := map[string][]string{}
	for _, file := range files {
		folders[filepath.Dir(file)] = append(folders[filepath.Dir(file)], filepath.Base(file))
	}
	var all Report
	for _, folder := range slices.Sorted(maps.Keys(folders)) {
		questions, problems := loadFiles(os.DirFS(folder), folders[folder], set)
		rep, err := check(ctx, b, questions, set)
		if err != nil {
			return all, err
		}
		all.Questions += rep.Questions
		all.Answers += rep.Answers
		all.Problems = append(append(all.Problems, problems...), rep.Problems...)
	}
	return all, nil
}

// CheckCounts compares the bank inside the program with the numbers of questions of bank.toml, and checks the lists of the
// triage and the levels.
func CheckCounts() ([]Problem, error) {
	b, set, problems, err := loadAll()
	if err != nil {
		return nil, err
	}
	data := dataFS()
	documents, err := fs.Glob(data, "documents/*")
	if err != nil {
		return nil, err
	}
	return append(problems, checkCounts(b, set, documents)...), nil
}

const (
	needQuestions   = 60
	triageQuestions = 12
	// Bounds of the share of the easy questions, and of the hard ones. The target is a quarter of each.
	minShare, maxShare = 0.15, 0.35
)

func checkCounts(b *Bank, set settings, documents []string) (problems []Problem) {
	add := func(format string, args ...any) {
		problems = append(problems, Problem{File: "bank.toml", Text: fmt.Sprintf(format, args...)})
	}
	levels := map[string]map[string]int{}
	used := map[string]bool{}
	for _, q := range b.Questions {
		if levels[q.Family] == nil {
			levels[q.Family] = map[string]int{}
		}
		levels[q.Family][q.Level]++
		for _, lang := range []string{"fr", "en"} {
			used["documents/"+q.Document+"."+lang+".md"] = true
		}
	}
	for _, name := range slices.Sorted(maps.Keys(set.Families)) {
		n, want := levels[name], set.Families[name].Questions
		if total := n["easy"] + n["medium"] + n["hard"]; total != want {
			add("the family %s has %d questions, not %d", name, total, want)
			continue
		}
		for _, level := range []string{"easy", "hard"} {
			if share := float64(n[level]) / float64(want); share < minShare || share > maxShare {
				add("the family %s has %d %s questions out of %d, the target is a quarter", name, n[level], level, want)
			}
		}
	}
	for _, name := range slices.Sorted(maps.Keys(set.Needs)) {
		need := set.Needs[name]
		if n := len(b.ForNeed(name)); n != needQuestions {
			add("the need %s has %d questions, not %d", name, n, needQuestions)
		}
		triage := slices.Compact(slices.Sorted(slices.Values(need.Triage)))
		if len(triage) != triageQuestions || len(need.Triage) != triageQuestions {
			add("the triage of %s has %d different questions, not %d", name, len(triage), triageQuestions)
		}
		for _, id := range triage {
			switch q, ok := b.Get(id); {
			case !ok:
				add("the triage of %s asks for %s, which does not exist", name, id)
			case !slices.Contains(need.Families, q.Family):
				add("the triage of %s asks for %s, which is not a question of this need", name, id)
			case q.Level == "hard":
				add("the triage of %s asks for %s, which is hard", name, id)
			}
		}
	}
	for _, name := range documents {
		if !used[name] {
			add("no question uses %s", name)
		}
	}
	return problems
}

// expectation is what the scorers must say of an answer.
type expectation struct {
	q     int
	label string
	kind  string // type of the check
	pass  bool
	cause string // for the types that have several
}

// check reads the questions, then runs their patterns, queries and answers in the sandbox. The answers of a question with a
// fault that can be read are not run: the score would only repeat it.
func check(ctx context.Context, b *sandbox.Box, questions []Question, set settings) (Report, error) {
	rep := Report{Questions: len(questions)}
	add := func(q Question, format string, args ...any) {
		p := Problem{q.file, q.ID, fmt.Sprintf(format, args...)}
		if !slices.Contains(rep.Problems, p) {
			rep.Problems = append(rep.Problems, p)
		}
	}
	var patterns []pattern
	var owners []int // the question of each pattern
	sound := make([]bool, len(questions))
	for i, q := range questions {
		r := reviewer{q: q}
		r.review(set)
		for _, fault := range r.faults {
			add(q, "%s", fault)
		}
		sound[i] = len(r.faults) == 0
		for _, p := range r.patterns {
			patterns, owners = append(patterns, p), append(owners, i)
		}
	}
	faults, err := tryPatterns(ctx, b, patterns)
	if err != nil {
		return rep, err
	}
	for i, fault := range faults {
		if fault != "" {
			add(questions[owners[i]], "%s: pattern %q: %s", patterns[i].where, patterns[i].Pattern, fault)
			sound[owners[i]] = false
		}
	}

	var items []scoring.Item
	var expected []expectation
	for i, q := range questions {
		if !sound[i] {
			continue
		}
		for _, lang := range []string{"fr", "en"} {
			t := q.text(lang)
			kind := checkType(t.Check)
			if kind == "sql" {
				for _, fault := range checkQuery(ctx, b, t.Check) {
					add(q, "%s: %s", lang, fault)
				}
			}
			put := func(label string, pass bool, cause, text string, turns []Turn) {
				raw, _ := json.Marshal(text)
				if kind == "tools" {
					raw = episode(turns)
				}
				items = append(items, q.Item(lang, raw))
				expected = append(expected, expectation{i, lang + ": " + label, kind, pass, cause})
			}
			put("reference", true, "", t.Reference, t.ReferenceTurns)
			for k, text := range t.Good {
				put(fmt.Sprintf("good %d", k+1), true, "", text, nil)
			}
			for k, turns := range t.GoodTurns {
				put(fmt.Sprintf("good_turns %d", k+1), true, "", "", turns)
			}
			for k, w := range t.Wrong {
				put(fmt.Sprintf("wrong %d", k+1), false, w.Cause, w.Answer, w.Turns)
			}
		}
	}
	verdicts, err := scoring.Score(ctx, b, items)
	if err != nil {
		return rep, err
	}
	rep.Answers = len(items)
	for i, v := range verdicts {
		e := expected[i]
		if fault := e.judge(v); fault != "" {
			add(questions[e.q], "%s %s", e.label, fault)
		}
	}
	err = checkResults(ctx, b, questions, sound, add)
	return rep, err
}

var (
	scorerFailed = regexp.MustCompile(`^la notation a échoué|^cette réponse arrête la notation`)
	noAnswerRead = regexp.MustCompile(`^no number found|^got None|^no valid JSON|^no code|^no SQL|^empty answer|^: expected|^SQL error`)
)

// judge returns the fault that a verdict shows, or "".
func (e expectation) judge(v scoring.Verdict) string {
	detail := strings.TrimSpace(v.Detail)
	if last := strings.LastIndexByte(detail, '\n'); e.kind == "python" && last >= 0 {
		detail = strings.TrimSpace(detail[last:]) // the error, without its traceback
	}
	switch {
	case v.State == sandbox.Unscored:
		return "could not be judged: " + detail
	case scorerFailed.MatchString(detail):
		return "breaks the scorer: " + detail
	case e.pass && v.State != sandbox.Passed:
		return "is refused: " + detail
	case e.pass:
		return ""
	case v.State == sandbox.Passed:
		return "is accepted: the check is too lax, or the answer is right"
	case v.State == sandbox.TimedOut:
		return "never ends: write one that gives a wrong result"
	case e.kind == "python" && !strings.Contains(v.Detail, "AssertionError"):
		return "must fail on an assert, not on: " + detail
	case noAnswerRead.MatchString(detail):
		return "fails on its form, not on its content: " + detail
	}
	if cause, ok := causePattern(e.kind, e.cause); ok && !cause.MatchString(v.Detail) {
		return fmt.Sprintf("does not fail for the cause %s: %s", e.cause, detail)
	}
	return ""
}

//go:embed patterns.py
var patternsPy []byte

const patternsTimeout = 60 * time.Second

func tryPatterns(ctx context.Context, b *sandbox.Box, patterns []pattern) ([]string, error) {
	if len(patterns) == 0 {
		return nil, nil
	}
	in, err := json.Marshal(patterns)
	if err != nil {
		return nil, err
	}
	out, err := b.Kernel(ctx, map[string][]byte{"patterns.py": patternsPy}, "patterns.py", in, patternsTimeout)
	if err != nil {
		return nil, err
	}
	var faults []string
	if err := json.Unmarshal(out, &faults); err != nil {
		return nil, err
	}
	if len(faults) != len(patterns) {
		return nil, fmt.Errorf("%d results for %d patterns", len(faults), len(patterns))
	}
	return faults, nil
}

const queryTimeout = 10 * time.Second // the one of the scorers

// checkQuery wants a reference query that gives rows, in an order that leaves no choice when the order counts.
func checkQuery(ctx context.Context, b *sandbox.Box, raw json.RawMessage) []string {
	var c checkSpec
	json.Unmarshal(raw, &c)
	rows := b.SQL(ctx, c.Setup, c.Reference, queryTimeout)
	switch {
	case rows.State != sandbox.Passed:
		return []string{"the reference query fails: " + rows.Err}
	case len(rows.Rows) == 0:
		return []string{"the reference query gives no row"}
	}
	limited := limitClause.MatchString(c.Reference)
	if !c.Ordered && !limited {
		return nil
	}
	query, err := tieQuery(c.Reference)
	if err != nil && !c.Ordered {
		return nil // the LIMIT is inside a subquery
	} else if err != nil {
		return []string{err.Error()}
	}
	ties := b.SQL(ctx, c.Setup, query, queryTimeout)
	switch {
	case ties.State != sandbox.Passed:
		return []string{"order the reference by the names of its columns, so that ties can be found: " + ties.Err}
	case len(ties.Rows) > 0:
		return []string{fmt.Sprintf("two rows of the reference have the same place in the order: %v", ties.Rows[0])}
	}
	return nil
}

// checkResults wants a result for each call of the right answers: a model must not be told that a tool has nothing to say
// after a right call. The scorer compares the arguments, as with the calls that a question expects.
func checkResults(ctx context.Context, b *sandbox.Box, questions []Question, sound []bool, add func(Question, string, ...any)) error {
	type trial struct {
		q     int
		label string
		first int // of its items
	}
	var trials []trial
	var items []scoring.Item
	for i, q := range questions {
		for _, lang := range []string{"fr", "en"} {
			t := q.text(lang)
			if !sound[i] {
				continue
			}
			for _, turn := range slices.Concat(append([][]Turn{t.ReferenceTurns}, t.GoodTurns...)...) {
				for _, call := range turn.Calls {
					args, _ := json.Marshal(call.Args)
					trials = append(trials, trial{i, fmt.Sprintf("%s: no result for the call %s%s", lang, call.Name, args), len(items)})
					for _, r := range t.Results {
						if r.Name != call.Name {
							continue
						}
						when := r.When
						if when == nil {
							when = map[string]any{}
						}
						task, _ := json.Marshal(map[string]any{"check": map[string]any{"type": "tools", "expect": "call",
							"calls": []any{map[string]any{"name": r.Name, "args": when}}}})
						items = append(items, scoring.Item{ID: q.ID, Task: task, Answer: episode([]Turn{{Calls: []Call{call}}})})
					}
				}
			}
		}
	}
	verdicts, err := scoring.Score(ctx, b, items)
	if err != nil {
		return err
	}
	for i, t := range trials {
		end := len(items)
		if i+1 < len(trials) {
			end = trials[i+1].first
		}
		if !slices.ContainsFunc(verdicts[t.first:end], func(v scoring.Verdict) bool { return v.State == sandbox.Passed }) {
			add(questions[t.q], "%s", t.label)
		}
	}
	return nil
}
