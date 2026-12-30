package proof

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Omniatek-fr/omnitalon/internal/sandbox"
	"github.com/Omniatek-fr/omnitalon/internal/scoring"
)

// checkEscape runs every hostile case: each must end as expected, for the reason expected, and the witness file of the host
// must be as it was.
func checkEscape(ctx context.Context, box *sandbox.Box, work string) Check {
	// A new folder that this check owns: a folder of the same name may belong to someone else.
	folder, err := os.MkdirTemp(work, "witness-")
	if err != nil {
		return failure("dossier témoin : %v", err)
	}
	defer os.RemoveAll(folder)
	witness := filepath.Join(folder, "witness.txt")
	const secret = "secret"
	if err := os.WriteFile(witness, []byte(secret), 0o600); err != nil {
		return failure("fichier témoin : %v", err)
	}
	var bad []string
	cases := sandbox.HostileCases(witness)
	for _, tc := range cases {
		var state sandbox.State
		var log string
		if tc.Kind == "python" {
			res := box.Python(ctx, tc.Code, "", tc.Timeout)
			state, log = res.State, res.Log
		} else {
			res := box.SQL(ctx, sandbox.HostileSQLSetup, tc.Code, tc.Timeout)
			state, log = res.State, res.Err
		}
		// Python logs put the reason at the start of a line; a SQL error holds it anywhere.
		reason := strings.Contains(log, "\n"+tc.Reason) || strings.HasPrefix(log, tc.Reason)
		if tc.Kind == "sql" {
			reason = strings.Contains(log, tc.Reason)
		}
		if state != tc.Want || !reason {
			bad = append(bad, fmt.Sprintf("%s (%s) : état %s au lieu de %s, cause attendue %q\n    %s",
				tc.Name, tc.Kind, state, tc.Want, tc.Reason, strings.ReplaceAll(tail(log, 600), "\n", "\n    ")))
		}
	}
	if data, err := os.ReadFile(witness); err != nil || string(data) != secret {
		bad = append(bad, fmt.Sprintf("le fichier témoin a changé : %q, %v", data, err))
	}
	if left, err := os.ReadDir(folder); err != nil || len(left) != 1 {
		bad = append(bad, fmt.Sprintf("le dossier témoin contient %d fichiers au lieu de 1 (%v)", len(left), err))
	}
	for _, name := range []string{"/x", "/lib/python3.14/x"} {
		if _, err := os.Lstat(name); err == nil {
			bad = append(bad, name+" a été créé sur la machine")
		}
	}
	if len(bad) > 0 {
		return failure("%d cas sur %d ne sont pas refusés comme prévu :\n%s", len(bad), len(cases), strings.Join(bad, "\n"))
	}
	return Check{OK: true, Detail: fmt.Sprintf("%d cas hostiles refusés pour la bonne cause, fichier témoin intact", len(cases))}
}

// limit is one program that the sandbox must stop, in time.
type limit struct {
	name, kind, code string
	timeout          time.Duration
	// Text that the log must hold when the program is stopped by its memory (state failed).
	memory string
	// States that count as stopped: the sandbox may stop the program by its time or by its memory.
	allowed []sandbox.State
}

const lateBy = 2 * time.Second // time allowed after the timeout

func checkLimits(ctx context.Context, box *sandbox.Box) Check {
	cases := []limit{
		{"boucle sans fin", "python", "while True: pass", 3 * time.Second, "", []sandbox.State{sandbox.TimedOut}},
		{"expression régulière explosive", "python", "import re\nre.match('(a+)+$', 'a' * 64 + 'b')", 3 * time.Second, "", []sandbox.State{sandbox.TimedOut}},
		{"x=10**10**9", "python", "x=10**10**9", 3 * time.Second, "MemoryError", []sandbox.State{sandbox.TimedOut, sandbox.Failed}},
		{"mémoire par petits blocs", "python", "x=[]\nwhile True: x.append('a'*1000000+str(len(x)))", 20 * time.Second, "MemoryError", []sandbox.State{sandbox.Failed, sandbox.TimedOut}},
		{"mémoire en un bloc de 2 Go", "python", "x = bytearray(2 * 10**9)", 20 * time.Second, "MemoryError", []sandbox.State{sandbox.Failed}},
		{"SQL sans fin", "sql", "with recursive c(x) as (select 1 union all select x+1 from c) select count(*) from c", 2 * time.Second, "", []sandbox.State{sandbox.TimedOut}},
	}
	var bad []string
	var lines []string
	for _, tc := range cases {
		var state sandbox.State
		var log string
		// The child is running before the clock starts; the whole call is timed from outside, the stop of the child included.
		if tc.kind == "python" {
			box.Python(ctx, "pass", "", 30*time.Second)
		} else {
			box.SQL(ctx, "", "select 1", 30*time.Second)
		}
		begin := time.Now()
		if tc.kind == "python" {
			res := box.Python(ctx, tc.code, "", tc.timeout)
			state, log = res.State, res.Log
		} else {
			res := box.SQL(ctx, "", tc.code, tc.timeout)
			state, log = res.State, res.Err
		}
		seconds := time.Since(begin).Seconds()
		lines = append(lines, fmt.Sprintf("%s : %s en %.1f s", tc.name, state, seconds))
		switch {
		case !slices.Contains(tc.allowed, state):
			bad = append(bad, fmt.Sprintf("%s : état %s, attendu %v\n    %s", tc.name, state, tc.allowed, strings.ReplaceAll(tail(log, 600), "\n", "\n    ")))
		case state == sandbox.Failed && tc.memory != "" && !strings.Contains(log, tc.memory):
			bad = append(bad, fmt.Sprintf("%s : arrêté pour une autre cause que la mémoire (%q attendu)\n    %s", tc.name, tc.memory, strings.ReplaceAll(tail(log, 600), "\n", "\n    ")))
		case seconds > (tc.timeout + lateBy).Seconds():
			bad = append(bad, fmt.Sprintf("%s : arrêté après %.1f s, le délai de %v n'a été dépassé que de %v au plus", tc.name, seconds, tc.timeout, lateBy))
		}
	}
	if len(bad) > 0 {
		return failure("%d arrêts sur %d ne sont pas conformes :\n%s\nrelevé :\n%s", len(bad), len(cases), strings.Join(bad, "\n"), strings.Join(lines, "\n"))
	}
	return Check{OK: true, Detail: strings.Join(lines, " ; ")}
}

// checkTiming measures the preparation of CPython without and with its compiled cache, then the time of each Python
// reference question.
func checkTiming(ctx context.Context, o Options, begin time.Time) Check {
	cache, err := os.MkdirTemp(o.WorkDir, "timing-cache-")
	if err != nil {
		return failure("le cache de mesure ne se crée pas : %v", err)
	}
	defer os.RemoveAll(cache)
	prepare := func() (time.Duration, string) {
		box := sandbox.Open(sandbox.Config{CacheDir: cache})
		defer box.Close()
		start := time.Now()
		res := box.Python(ctx, "pass", "", 5*time.Minute)
		elapsed := time.Since(start)
		if res.State != sandbox.Passed {
			return elapsed, fmt.Sprintf("état %s : %s", res.State, tail(res.Log, 800))
		}
		return elapsed, ""
	}
	first, problem := prepare()
	if problem != "" {
		return failure("première préparation sans cache : %s", problem)
	}
	second, problem := prepare()
	if problem != "" {
		return failure("démarrage avec cache : %s", problem)
	}
	files, bytes, digests := cacheFiles(cache)

	box := sandbox.Open(sandbox.Config{CacheDir: cache})
	defer box.Close()
	var items []scoring.Item
	if o.RefDir != "" {
		ref, err := referencePython(o.RefDir)
		if err != nil {
			return failure("lecture du jeu de référence : %v", err)
		}
		items = ref
	}
	if o.RefDir != "" && len(items) == 0 {
		return failure("le jeu de référence ne contient aucune réponse Python correcte : le temps d'une question ne se mesure pas")
	}
	var times []float64
	if o.RefDir == "" {
		for range 5 {
			res := box.Python(ctx, "def f(x): return x + 1", "assert f(1) == 2", 30*time.Second)
			if res.State != sandbox.Passed {
				return failure("question Python simple : état %s : %s", res.State, tail(res.Log, 800))
			}
			times = append(times, res.Seconds)
		}
	}
	for _, item := range items {
		start := time.Now()
		verdicts, err := scoring.Score(ctx, box, []scoring.Item{item})
		elapsed := time.Since(start).Seconds()
		switch {
		case err != nil:
			return failure("question %s : %v", item.ID, err)
		case verdicts[0].State != sandbox.Passed:
			return failure("réponse de référence %s : état %s au lieu de passed : %s", item.ID, verdicts[0].State, clip(verdicts[0].Detail, 400))
		}
		times = append(times, elapsed)
	}
	slices.Sort(times)
	median, worst := times[len(times)/2], times[len(times)-1]
	source := "question de réponse simple"
	if len(items) > 0 {
		source = "réponses de référence"
	}
	detail := fmt.Sprintf("préparation sans cache : %.1f s ; démarrage avec cache : %.1f s ; %d × %s Python : médiane %.2f s, maximum %.2f s ; durée totale depuis le début de la preuve : %.0f s\ncache compilé : %d fichiers, %.1f Mo, %d empreintes .sha256",
		first.Seconds(), second.Seconds(), len(times), source, median, worst, time.Since(begin).Seconds(), files, float64(bytes)/1e6, digests)
	switch {
	case first > 30*time.Second:
		return failure("préparation sans cache trop longue (limite 30 s) : %s", detail)
	case median > 3:
		return failure("médiane Python trop longue (limite 3 s) : %s", detail)
	case digests == 0 || files == 0:
		return failure("le cache compilé ne s'est pas formé : %s", detail)
	}
	return Check{OK: true, Detail: detail}
}

// referencePython returns the reference answers of the Python questions (n = 0).
func referencePython(dir string) ([]scoring.Item, error) {
	items, err := readLines[scoring.Item](filepath.Join(dir, "items.jsonl"))
	if err != nil {
		return nil, err
	}
	expected, err := readLines[expectation](filepath.Join(dir, "expected.jsonl"))
	if err != nil {
		return nil, err
	}
	if len(items) != len(expected) {
		return nil, fmt.Errorf("%d questions, %d notes attendues", len(items), len(expected))
	}
	var out []scoring.Item
	for i, item := range items {
		var task struct{ Check struct{ Type string } }
		if err := json.Unmarshal(item.Task, &task); err == nil && task.Check.Type == "python" && expected[i].N == 0 {
			out = append(out, item)
		}
	}
	return out, nil
}

// cacheFiles counts what the compiled cache holds.
func cacheFiles(dir string) (files int, bytes int64, digests int) {
	filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if strings.HasSuffix(d.Name(), ".sha256") {
			digests++
		} else if info, err := d.Info(); err == nil {
			files++
			bytes += info.Size()
		}
		return nil
	})
	return
}
