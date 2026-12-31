package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Omniatek-fr/omnitalon/internal/api"
	"github.com/Omniatek-fr/omnitalon/internal/fault"
	"github.com/Omniatek-fr/omnitalon/internal/measure"
	"github.com/Omniatek-fr/omnitalon/internal/models"
	"github.com/Omniatek-fr/omnitalon/internal/sandbox"
	"github.com/Omniatek-fr/omnitalon/internal/store"
)

// The command works on the folder of a program that runs a trial, on one that was never used, and on a damaged one.
func TestReport(t *testing.T) {
	temp := t.TempDir() // of this test alone, to see what is left in it
	t.Setenv("TMPDIR", temp)
	t.Setenv("TMP", temp)
	dir := t.TempDir()
	if text := Report(t.Context(), dir, "test"); !strings.Contains(text, "no trial was ever prepared") {
		t.Errorf("a new folder:\n%s", text)
	}

	s, err := store.Open(DatabasePath(dir))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(s.SetSetting(keySettings, api.Settings{Folder: "/data/Letters of Zoe/llm"}))
	o := models.Offer{ID: "x/q4", Name: "X", Files: []models.File{{Path: "x.gguf", Size: 5 << 20, Role: "weights"}}}
	id, err := s.CreateTrial(store.Trial{Need: api.Need{Need: "chat", Formula: "express", TestLang: "fr"}, Ctx: 8192}, []models.Offer{o}, 1, nil)
	must(err)
	w, err := s.Trial(id)
	must(err)
	config := measure.Config{ModelID: "x/q4", Variant: "vulkan", Ctx: 8192, Settings: []string{"ub/1024"}}
	row, err := s.CountStart(w.Candidates[0].ID, measure.Triage, "k", config)
	must(err)
	must(s.SetLoaded(row, measure.Loaded{LoadS: 3, CardLayers: 12, TotalLayers: 33, Command: []string{"llama-server", "-m", "/data/Letters of Zoe/llm/x.gguf"}}))
	must(s.AddStep(id, row, measure.Step{Stage: measure.Triage, Kind: measure.Question, Item: "q-1", Pass: 1},
		measure.Reading{WallS: 2, WriteTPS: 41.5, State: sandbox.Failed, Answer: []byte(`"the words of the model"`), Detail: "its words too"}, 2))
	must(s.SetConfigFault(id, row, fault.New("model.memory", nil, "layers", 12, "of", 33), 0))

	text := Report(t.Context(), dir, "test") // the database is open here, as in a program that runs
	for _, want := range []string{"trial 1", "need {\"need\":\"chat\"", "x/q4, vulkan, context 8192, ub/1024", "12 of 33 layers", "triage question q-1 pass 1: 2.0 s", "41.5/s, failed",
		"fault model.memory layers=12 of=33", "command llama-server -m <models>/x.gguf", "not asked during a trial", `settings = {`} {
		if !strings.Contains(text, want) {
			t.Errorf("no %q", want)
		}
	}
	for _, private := range []string{"Zoe", "words", dir} {
		if strings.Contains(text, private) {
			t.Errorf("%q is in the report", private)
		}
	}
	if t.Failed() {
		t.Log(text)
	}

	broken := t.TempDir()
	must(os.WriteFile(DatabasePath(broken), []byte(strings.Repeat("not a database ", 1000)), 0o600))
	must(os.WriteFile(filepath.Join(broken, "omnitalon.log"), []byte("what happened\n"), 0o600))
	if text := Report(t.Context(), broken, "test"); !strings.Contains(text, "error: the database cannot be read") || !strings.Contains(text, "what happened") {
		t.Errorf("a damaged database:\n%s", text)
	}
	if left, _ := filepath.Glob(filepath.Join(temp, "omnitalon-report-*")); len(left) > 0 {
		t.Errorf("left behind: %v", left)
	}
}
