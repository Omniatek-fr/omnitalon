package proof

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Omniatek-fr/omnitalon/internal/guard"
	"github.com/Omniatek-fr/omnitalon/internal/sandbox"
)

// TestMain also plays the guard of the sandbox, on macOS.
func TestMain(m *testing.M) {
	if len(os.Args) == 2 && os.Args[1] == guard.Command {
		os.Exit(guard.Main())
	}
	os.Exit(m.Run())
}

func report() Report {
	return Report{Version: "0.0.1", OS: "test", CPU: "test", Checks: []Check{
		{ID: "scores", Title: "Notes", OK: true, Detail: "1500 notes identiques"},
		{ID: "escape", Title: "Évasion", OK: false, Detail: "écriture à la racine : FileNotFoundError manquant"},
	}}
}

func TestReportFailsOnOneBadCheck(t *testing.T) {
	r := report()
	if !r.Failed() || r.ExitCode() != 1 {
		t.Fatalf("one bad check must fail the report: failed=%v exit=%d", r.Failed(), r.ExitCode())
	}
	out := filepath.Join(t.TempDir(), "rapport.json")
	if err := Write(out, r); err != nil {
		t.Fatal(err)
	}
	md, err := os.ReadFile(filepath.Join(filepath.Dir(out), "rapport.md"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"escape", "ÉCHEC", "écriture à la racine : FileNotFoundError manquant"} {
		if !strings.Contains(string(md), want) {
			t.Errorf("the .md lacks %q:\n%s", want, md)
		}
	}
	r.Checks[1].OK = true
	if r.Failed() || r.ExitCode() != 0 {
		t.Errorf("all checks pass: failed=%v exit=%d", r.Failed(), r.ExitCode())
	}
}

func TestSkippedIsNotPassed(t *testing.T) {
	r := Report{Checks: []Check{{ID: "engine", Title: "Moteur", Skipped: "glibc 2.36, 2.38 requise"}}}
	if r.Failed() {
		t.Error("a skipped check does not fail the run")
	}
	for _, text := range []string{r.Checks[0].Line(), r.Markdown()} {
		if !strings.Contains(text, "SAUTÉ") || !strings.Contains(text, "glibc 2.36, 2.38 requise") || strings.Contains(text, "RÉUSSI") {
			t.Errorf("a skipped check must read as skipped, with its reason: %q", text)
		}
	}
	// Even a check marked OK that carries a reason is skipped.
	if got := (Check{ID: "x", OK: true, Skipped: "raison"}).Status(); got != "SAUTÉ" {
		t.Errorf("status %q", got)
	}
}

// Skipping the report file must not hide the files next to it.
func TestSnapshotSkipsOnlyTheReport(t *testing.T) {
	temp, err := filepath.EvalSymlinks(t.TempDir()) // macOS gives /var, a link to /private/var
	if err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	for _, name := range []string{"TMPDIR", "TMP", "TEMP"} {
		t.Setenv(name, temp)
	}
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	for _, name := range []string{"a.txt", "rapport.json", "rapport.md", "z.txt"} {
		if err := os.WriteFile(filepath.Join(temp, name), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	work := filepath.Join(temp, "work")
	if err := os.MkdirAll(work, 0o755); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(work, "inside"), []byte("x"), 0o600)
	snap := takeSnapshot(Options{WorkDir: work, Out: filepath.Join(temp, "rapport.json")})
	for _, name := range []string{"a.txt", "z.txt"} {
		if _, ok := snap.entries[filepath.Join(temp, name)]; !ok {
			t.Errorf("%s is missing from the snapshot", name)
		}
	}
	for _, name := range []string{"rapport.json", "rapport.md", "work", filepath.Join("work", "inside")} {
		if _, ok := snap.entries[filepath.Join(temp, name)]; ok {
			t.Errorf("%s must be ignored", name)
		}
	}
}

func isolate(t *testing.T, temp string) {
	t.Helper()
	home := t.TempDir()
	for _, name := range []string{"TMPDIR", "TMP", "TEMP"} {
		t.Setenv(name, temp)
	}
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
}

// A folder that cannot be compared must fail the check, not pass it as empty.
func TestMissingRootFailsTheCheck(t *testing.T) {
	isolate(t, filepath.Join(t.TempDir(), "absent"))
	o := Options{WorkDir: t.TempDir()}
	got := checkLeftovers(context.Background(), o, takeBaseline(o))
	if got.OK || !strings.Contains(got.Detail, "rien n'a été comparé") {
		t.Errorf("%+v", got)
	}
}

// A temporary folder that is a link is walked: a new file below it is seen.
func TestLinkedRootIsCompared(t *testing.T) {
	real := t.TempDir()
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(real, link); err != nil {
		t.Skip("no links here:", err)
	}
	isolate(t, link)
	o := Options{WorkDir: t.TempDir()}
	before := takeBaseline(o)
	if err := os.WriteFile(filepath.Join(real, "new.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Another program may have written the file: without Strict it is listed, and the check passes.
	for _, strict := range []bool{true, false} {
		o.Strict = strict
		got := checkLeftovers(context.Background(), o, before)
		if got.OK == strict || !strings.Contains(got.Detail, "new.txt") {
			t.Errorf("strict %v: %+v", strict, got)
		}
	}
}

// Neither of the two files of a report may replace a file of the user.
func TestReportKeepsTheFilesOfTheUser(t *testing.T) {
	dir := t.TempDir()
	notes := filepath.Join(dir, "notes.md")
	os.WriteFile(notes, []byte("mes notes\n"), 0o600)
	for _, name := range []string{"notes.json", "notes.md", "new.md", "sans-extension"} {
		if err := Write(filepath.Join(dir, name), report()); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if left, _ := os.ReadDir(dir); len(left) != 1 {
		t.Errorf("files written after a refusal: %v", left)
	}
	if data, _ := os.ReadFile(notes); string(data) != "mes notes\n" {
		t.Errorf("notes.md was overwritten: %q", data)
	}
	for range 2 { // the second report replaces the first one
		if err := Write(filepath.Join(dir, "rapport.json"), report()); err != nil {
			t.Error(err)
		}
	}
}

// Without a correct answer or without a wrong one, a bank proves nothing.
func TestEmptyOrOneSidedBankFails(t *testing.T) {
	for _, tc := range []struct{ n, right, wrong int }{{0, 0, 0}, {5, 5, 0}, {5, 0, 5}} {
		if got := bankCheck(&problems{}, "python", tc.n, tc.right, tc.wrong, "ok"); got.OK || !strings.Contains(got.Detail, "insuffisant") {
			t.Errorf("%+v: %+v", tc, got)
		}
	}
	if got := bankCheck(&problems{}, "python", 5, 3, 2, "ok"); !got.OK || !strings.Contains(got.Detail, "3 correctes, 2 fausses") {
		t.Errorf("%+v", got)
	}
}

// The witness folder of a run is its own: a folder of the same name in the working folder is left alone.
func TestForeignWitnessFolderIsKept(t *testing.T) {
	work := t.TempDir()
	foreign := filepath.Join(work, "witness")
	if err := os.MkdirAll(foreign, 0o755); err != nil {
		t.Fatal(err)
	}
	keep := filepath.Join(foreign, "mine.txt")
	os.WriteFile(keep, []byte("x"), 0o600)
	box := sandbox.Open(sandbox.Config{Exe: filepath.Join(work, "missing")})
	defer box.Close()
	checkEscape(context.Background(), box, work)
	if _, err := os.Stat(keep); err != nil {
		t.Error(err)
	}
	if left, _ := os.ReadDir(work); len(left) != 1 {
		t.Errorf("the check left folders behind: %v", left)
	}
}
