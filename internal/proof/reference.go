package proof

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Omniatek-fr/omnitalon/internal/sandbox"
	"github.com/Omniatek-fr/omnitalon/internal/scoring"
)

type expectation struct {
	ID      string  `json:"id"`
	N       int     `json:"n"`
	Pass    bool    `json:"pass"`
	Partial float64 `json:"partial"`
	Detail  string  `json:"detail"`
}

func readLines[T any](path string) ([]T, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	var out []T
	lines := json.NewDecoder(bufio.NewReader(file))
	for lines.More() {
		var v T
		if err := lines.Decode(&v); err != nil {
			return nil, fmt.Errorf("%s : %w", filepath.Base(path), err)
		}
		out = append(out, v)
	}
	return out, nil
}

// timedReference scores the private reference set once and gives the three checks that depend on it. The time of the
// scoring is in "scores".
func timedReference(ctx context.Context, box *sandbox.Box, dir string) (scores, python, sql Check) {
	begin := time.Now()
	scores, python, sql = reference(ctx, box, dir)
	scores.ID, python.ID, sql.ID = "scores", "python-bank", "sql-bank"
	scores.Seconds = time.Since(begin).Seconds()
	return
}

// problems lists what did not go as expected; it is short on purpose: it names ids and causes, not the private text.
type problems struct {
	wrong    []string
	unscored map[string]int // cause → number of answers
}

func (p *problems) unscore(cause string) {
	if p.unscored == nil {
		p.unscored = map[string]int{}
	}
	p.unscored[clip(strings.SplitN(strings.TrimSpace(cause), "\n", 2)[0], 300)]++
}

func (p *problems) empty() bool { return len(p.wrong) == 0 && len(p.unscored) == 0 }

func (p *problems) text(total int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%d écarts sur %d réponses", len(p.wrong), total)
	for _, w := range p.wrong[:min(len(p.wrong), 15)] {
		b.WriteString("\n  " + w)
	}
	if len(p.wrong) > 15 {
		fmt.Fprintf(&b, "\n  … et %d autres", len(p.wrong)-15)
	}
	causes := make([]string, 0, len(p.unscored))
	count := 0
	for cause, n := range p.unscored {
		causes = append(causes, fmt.Sprintf("  %d × non notée : %s", n, cause))
		count += n
	}
	slices.Sort(causes)
	if count > 0 {
		fmt.Fprintf(&b, "\n%d réponses non notées (un état « non noté » est un échec du contrôle) :\n%s", count, strings.Join(causes, "\n"))
	}
	return b.String()
}

func reference(ctx context.Context, box *sandbox.Box, dir string) (scores, python, sql Check) {
	broken := func(format string, args ...any) (Check, Check, Check) {
		c := failure(format, args...)
		return c, c, c
	}
	items, err := readLines[scoring.Item](filepath.Join(dir, "items.jsonl"))
	if err != nil {
		return broken("lecture du jeu de référence : %v", err)
	}
	expected, err := readLines[expectation](filepath.Join(dir, "expected.jsonl"))
	if err != nil {
		return broken("lecture du jeu de référence : %v", err)
	}
	if len(items) == 0 || len(items) != len(expected) {
		return broken("%d questions, %d notes attendues", len(items), len(expected))
	}
	var want [2]float64
	data, err := os.ReadFile(filepath.Join(dir, "interval.json"))
	if err == nil {
		err = json.Unmarshal(data, &want)
	}
	if err != nil {
		return broken("lecture de interval.json : %v", err)
	}
	verdicts, err := scoring.Score(ctx, box, items)
	if err != nil {
		return broken("la notation s'est arrêtée : %v", err)
	}

	var other, py, sq problems
	count := map[string]int{}
	right, wrong := map[string]int{}, map[string]int{} // by bank: answers that must pass, answers that must not
	cats := map[string]string{}
	for i, exp := range expected {
		var task struct{ Check struct{ Type string } }
		if err := json.Unmarshal(items[i].Task, &task); err != nil {
			return broken("question %d illisible : %v", i+1, err)
		}
		kind, got := task.Check.Type, verdicts[i]
		group := &other
		switch kind {
		case "python":
			group = &py
		case "sql":
			group = &sq
		}
		count[kind]++
		bank := "scores"
		if kind == "python" || kind == "sql" {
			bank = kind
		}
		if exp.Pass {
			right[bank]++
		} else {
			wrong[bank]++
		}
		cats[exp.ID] = items[i].Category
		if got.ID != exp.ID {
			group.wrong = append(group.wrong, fmt.Sprintf("%s : identifiant reçu %s", exp.ID, got.ID))
			continue
		}
		if got.State == sandbox.Unscored {
			group.unscore(got.Detail)
			continue
		}
		role := "réponse fausse"
		if exp.N == 0 {
			role = "référence"
		}
		same := (got.State == sandbox.Passed) == exp.Pass
		extra := ""
		if kind != "python" && kind != "sql" {
			same = same && got.Partial != nil && *got.Partial == exp.Partial && got.Detail == exp.Detail
			if got.Partial != nil {
				extra = fmt.Sprintf(", note %v pour %v", *got.Partial, exp.Partial)
			}
		}
		if !same {
			line := fmt.Sprintf("%s #%d (%s, %s) : %s au lieu de pass=%v%s", exp.ID, exp.N, kind, role, got.State, exp.Pass, extra)
			if kind == "python" || kind == "sql" {
				line += "\n    " + tail(strings.ReplaceAll(got.Detail, "\n", "\n    "), 400)
			}
			group.wrong = append(group.wrong, line)
		}
	}

	lo, hi, err := scoring.Interval(ctx, box, verdicts, cats)
	if err != nil || math.Abs(lo-want[0]) > 1e-12 || math.Abs(hi-want[1]) > 1e-12 {
		other.wrong = append(other.wrong, fmt.Sprintf("intervalle %v %v (erreur : %v), attendu %v", lo, hi, err, want))
	}
	total := len(items) - count["python"] - count["sql"]
	scores = bankCheck(&other, "scores", total, right["scores"], wrong["scores"], fmt.Sprintf("%d réponses notées comme la référence, intervalle [%.4f, %.4f] identique", total, lo, hi))
	python = bankCheck(&py, "python", count["python"], right["python"], wrong["python"], fmt.Sprintf("%d réponses Python : références acceptées, fausses refusées", count["python"]))
	sql = bankCheck(&sq, "sql", count["sql"], right["sql"], wrong["sql"], fmt.Sprintf("%d réponses SQL : références acceptées, fausses refusées", count["sql"]))
	return
}

// bankCheck is the result of one group of answers. A group that holds no correct answer, or no wrong one, proves nothing
// about what the scorers accept or refuse, and one without any answer proves nothing at all.
func bankCheck(p *problems, name string, n, right, wrong int, ok string) Check {
	counts := fmt.Sprintf("%d correctes, %d fausses", right, wrong)
	switch {
	case !p.empty():
		return Check{Detail: p.text(n) + "\n" + counts}
	case n == 0 || name != "scores" && (right == 0 || wrong == 0):
		return Check{Detail: fmt.Sprintf("jeu de référence insuffisant pour %s : %s sur %d réponses ; il faut au moins une correcte et une fausse", name, counts, n)}
	}
	return Check{OK: true, Detail: ok + " (" + counts + ")"}
}
