// Package proof runs the checks that tell, on one PC, whether the sandbox, the scoring and the engine work. A check that
// cannot run says so and is never counted as passed.
package proof

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/Omniatek-fr/omnitalon/internal/sandbox"
)

// Check is the result of one control. Skipped is the reason why it did not run; OK is then false.
type Check struct {
	ID      string  `json:"id"`
	Title   string  `json:"title"`
	OK      bool    `json:"ok"`
	Skipped string  `json:"skipped,omitempty"`
	Detail  string  `json:"detail,omitempty"`
	Seconds float64 `json:"seconds"`
}

type Report struct {
	Version string  `json:"version"`
	OS      string  `json:"os"`
	CPU     string  `json:"cpu"`
	Checks  []Check `json:"checks"`
}

// Options are the inputs of Run. Out is the report file: it is the only file of the run that the leftovers check ignores,
// with the working folder.
type Options struct {
	RefDir, WorkDir string
	Online          bool
	Strict          bool // a new file in the user's folders is a failure, not an information
	Out, Version    string
	Progress        func(Check) // called with each check when it ends, if not nil
}

// Status is RÉUSSI, ÉCHEC or SAUTÉ.
func (c Check) Status() string {
	switch {
	case c.Skipped != "":
		return "SAUTÉ"
	case c.OK:
		return "RÉUSSI"
	}
	return "ÉCHEC"
}

// Line is the one line printed for the check.
func (c Check) Line() string {
	text := c.Detail
	if c.Skipped != "" {
		text = c.Skipped
	}
	first, _, more := strings.Cut(text, "\n")
	if more {
		first += " …"
	}
	return fmt.Sprintf("%-6s %-12s %6.1f s  %s", c.Status(), c.ID, c.Seconds, first)
}

// Failed is true when a check that ran did not pass. A skipped check is not a failure and is not a success.
func (r Report) Failed() bool {
	return slices.ContainsFunc(r.Checks, func(c Check) bool { return c.Skipped == "" && !c.OK })
}

func (r Report) ExitCode() int {
	if r.Failed() {
		return 1
	}
	return 0
}

// Markdown is the report as a document: every detail in full.
func (r Report) Markdown() string {
	var b strings.Builder
	fmt.Fprintf(&b, reportTitle+"\n\n- Version : %s\n- Système : %s\n- Processeur : %s\n\n", r.Version, r.OS, r.CPU)
	for _, c := range r.Checks {
		fmt.Fprintf(&b, "## %s — %s : %s (%.1f s)\n\n", c.ID, c.Title, c.Status(), c.Seconds)
		text := c.Detail
		if c.Skipped != "" {
			text = "Contrôle sauté : " + c.Skipped
		}
		if text != "" {
			fmt.Fprintf(&b, "```\n%s\n```\n\n", text)
		}
	}
	return b.String()
}

const reportTitle = "# Preuve Omnitalon"

// CheckOut refuses a report path that would destroy a file of the user: the report is a .json file, and the .md next to it
// must be new or an earlier report.
func CheckOut(path string) error {
	if !strings.EqualFold(filepath.Ext(path), ".json") {
		return fmt.Errorf("le rapport doit avoir un nom en .json : %s", path)
	}
	md := MarkdownPath(path)
	info, err := os.Lstat(md)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if info.Mode().IsRegular() {
		file, err := os.Open(md)
		if err != nil {
			return err
		}
		defer file.Close()
		if first, _ := bufio.NewReader(io.LimitReader(file, 1024)).ReadString('\n'); strings.TrimRight(first, "\r\n") == reportTitle {
			return nil
		}
	}
	return fmt.Errorf("%s existe et n'est pas un rapport d'Omnitalon : choisissez un autre nom", md)
}

// Write writes the report as JSON in path and as Markdown next to it, with the extension .md.
func Write(path string, r Report) error {
	if err := CheckOut(path); err != nil {
		return err
	}
	data, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(path, append(data, '\n'), 0o644); err != nil {
		return err
	}
	return os.WriteFile(MarkdownPath(path), []byte(r.Markdown()), 0o644)
}

// MarkdownPath is the .md file written next to the JSON report.
func MarkdownPath(path string) string {
	return strings.TrimSuffix(path, filepath.Ext(path)) + ".md"
}

// clip shortens a text for a report, and says so.
func clip(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) <= n {
		return s
	}
	for n > 0 && s[n]&0xC0 == 0x80 { // do not cut a character
		n--
	}
	return s[:n] + fmt.Sprintf(" … (+%d octets)", len(s)-n)
}

// tail keeps the end of a log: the error is there.
func tail(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) <= n {
		return s
	}
	cut := len(s) - n
	for cut < len(s) && s[cut]&0xC0 == 0x80 {
		cut++
	}
	return fmt.Sprintf("(… %d octets) ", cut) + s[cut:]
}

// timed runs a check and fills its identity and its duration.
func timed(id, title string, fn func() Check) Check {
	begin := time.Now()
	c := fn()
	c.ID, c.Title, c.Seconds = id, title, time.Since(begin).Seconds()
	return c
}

func failure(format string, args ...any) Check { return Check{Detail: fmt.Sprintf(format, args...)} }

// Run does every check and returns the report. It never panics on a failing check: the failure is the result.
func Run(ctx context.Context, o Options) Report {
	begin := time.Now()
	r := Report{Version: o.Version, OS: osName(), CPU: cpuName()}
	byID := map[string]Check{}
	titles := map[string]string{
		"scores": "Notes identiques à la référence", "python-bank": "Questions Python : références acceptées, fausses refusées",
		"sql-bank": "Questions SQL : références acceptées, fausses refusées", "escape": "Le code hostile ne sort pas du bac à sable",
		"limits": "Boucle, mémoire et délais arrêtés", "leftovers": "Rien ne reste après l'essai",
		"engine": "Moteur llama.cpp installé, démarré, interrogé, arrêté", "timing": "Durées de préparation et de réponse",
	}
	add := func(c Check) {
		c.Title = titles[c.ID]
		byID[c.ID] = c
		if o.Progress != nil {
			o.Progress(c)
		}
	}
	order := []string{"scores", "python-bank", "sql-bank", "escape", "limits", "leftovers", "engine", "timing"}
	finish := func() Report {
		for _, id := range order {
			c, ok := byID[id]
			if !ok {
				c = Check{ID: id, Title: titles[id], Detail: "contrôle non exécuté"}
			}
			c.Title = titles[id]
			r.Checks = append(r.Checks, c)
		}
		return r
	}

	if err := os.MkdirAll(o.WorkDir, 0o755); err != nil {
		for _, id := range order {
			add(Check{ID: id, Detail: fmt.Sprintf("dossier de travail inutilisable : %v", err)})
		}
		return finish()
	}
	before := takeBaseline(o) // before anything starts

	box := sandbox.Open(sandbox.Config{CacheDir: filepath.Join(o.WorkDir, "cache")})
	if o.RefDir == "" {
		const why = "pas de jeu de référence (--ref absent)"
		for _, id := range []string{"scores", "python-bank", "sql-bank"} {
			add(Check{ID: id, Skipped: why})
		}
	} else {
		scores, py, sql := timedReference(ctx, box, o.RefDir)
		add(scores)
		add(py)
		add(sql)
	}
	add(timed("escape", "", func() Check { return checkEscape(ctx, box, o.WorkDir) }))
	limits := timed("limits", "", func() Check { return checkLimits(ctx, box) })
	if err := box.Close(); err != nil {
		limits.OK, limits.Detail = false, limits.Detail+fmt.Sprintf("\nfermeture du bac à sable : %v", err)
	}
	add(limits)
	add(timed("engine", "", func() Check { return checkEngine(ctx, o) }))
	add(timed("timing", "", func() Check { return checkTiming(ctx, o, begin) }))
	add(timed("leftovers", "", func() Check { return checkLeftovers(ctx, o, before) }))
	return finish()
}

func osName() string {
	return fmt.Sprintf("%s (%s/%s)", systemName(), runtime.GOOS, runtime.GOARCH)
}
