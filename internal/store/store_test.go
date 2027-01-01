package store

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/Omniatek-fr/omnitalon/internal/api"
	"github.com/Omniatek-fr/omnitalon/internal/choice"
	"github.com/Omniatek-fr/omnitalon/internal/fault"
	"github.com/Omniatek-fr/omnitalon/internal/hardware"
	"github.com/Omniatek-fr/omnitalon/internal/measure"
	"github.com/Omniatek-fr/omnitalon/internal/models"
)

func open(t *testing.T, path string) *Store {
	t.Helper()
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func code(err error) string {
	if err == nil {
		return ""
	}
	return fault.Of(err).Code
}

func TestNewerDatabaseIsRefusedUntouched(t *testing.T) {
	path := filepath.Join(t.TempDir(), "é space.db")
	s := open(t, path)
	for pragma, want := range map[string]string{"journal_mode": "wal", "synchronous": "2", "foreign_keys": "1", "user_version": "2"} {
		var got string
		if err := s.db.QueryRow("PRAGMA " + pragma).Scan(&got); err != nil || got != want {
			t.Errorf("%s: %q %v", pragma, got, err)
		}
	}
	if err := s.exec("PRAGMA user_version=3"); err != nil {
		t.Fatal(err)
	}
	s.Close()
	before, _ := os.ReadFile(path)
	if _, err := Open(path); code(err) != "store.newer" {
		t.Fatalf("%v", err)
	}
	if after, _ := os.ReadFile(path); !bytes.Equal(before, after) {
		t.Error("the database was changed")
	}
}

// A database of the first beta, with its open trial, goes on.
func TestUpgrade(t *testing.T) {
	path := filepath.Join(t.TempDir(), "o.db")
	s := open(t, path)
	id, err := s.CreateTrial(Trial{Need: api.Need{Formula: "express"}}, []models.Offer{{ID: "a"}}, 1, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(s.exec("ALTER TABLE candidate DROP COLUMN spare"), s.exec("PRAGMA user_version=1")); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s = open(t, path)
	if w, err := s.Trial(id); err != nil || len(w.Candidates) != 1 || w.Candidates[0].Spare {
		t.Errorf("%+v %v", w, err)
	}
	var version int
	if err := s.db.QueryRow("PRAGMA user_version").Scan(&version); err != nil || version != 2 {
		t.Errorf("version %d, %v", version, err)
	}
}

func TestSettingsAndFiles(t *testing.T) {
	s := open(t, filepath.Join(t.TempDir(), "o.db"))
	need := api.Need{Need: "chat"}
	if found, err := s.Setting("need", &need); found || err != nil || need.Need != "chat" {
		t.Errorf("%v %v %+v", found, err, need)
	}
	for _, name := range []string{"code", "tools"} {
		if err := s.SetSetting("need", api.Need{Need: name}); err != nil {
			t.Fatal(err)
		}
	}
	if found, err := s.Setting("need", &need); !found || err != nil || need.Need != "tools" {
		t.Errorf("%v %v %+v", found, err, need)
	}
	s.AddFile(File{Path: "/m/a", ModelID: "a", Size: 1})
	s.AddFile(File{Path: "/m/a", ModelID: "a", Size: 2})
	s.AddFile(File{Path: "/m/b", ModelID: "b", Size: 3})
	s.RemoveFile("/m/b")
	if files, err := s.Files(); err != nil || len(files) != 1 || files[0].Size != 2 {
		t.Errorf("%+v %v", files, err)
	}
}

// Everything written is read back, by another start of the program.
func TestTrialRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "o.db")
	s := open(t, path)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	id, err := s.CreateTrial(Trial{Need: api.Need{Need: "chat", Formula: "full", TestLang: "fr"}, Ctx: 8192, BudgetS: 3600, Machine: hardware.Machine{Threads: 8}},
		[]models.Offer{{ID: "a/q4", Name: "A"}, {ID: "b/q4"}}, 1, map[string]*fault.Fault{"b/q4": fault.New("model.ctx", nil, "need", 8192)})
	must(err)
	if _, err := s.CreateTrial(Trial{Need: api.Need{Formula: "full"}}, nil, 0, nil); code(err) != "trial.open" {
		t.Errorf("a second open trial: %v", err)
	}
	w, err := s.Trial(id)
	must(err)
	a := w.Candidates[0].ID
	must(s.SetPaths(a, []string{"/m/a"}, []File{{Path: "/m/a", ModelID: "a/q4", Size: 7}}))
	config := measure.Config{ModelID: "a/q4", Ctx: 8192, Settings: []string{"ub/1024"}}
	for want := 1; want <= 2; want++ {
		if _, err := s.CountStart(a, "triage", "k", config); err != nil {
			t.Fatal(err)
		}
		if w, err = s.Trial(id); err != nil || len(w.Candidates[0].Configs) != 1 || w.Candidates[0].Configs[0].StartsOpen != want {
			t.Fatalf("start %d: %+v %v", want, w, err)
		}
	}
	c := w.Candidates[0].Configs[0].ID
	must(s.SetLoaded(c, measure.Loaded{LoadS: 3}))
	st := measure.Step{Stage: measure.Triage, Kind: measure.Question, Item: "x.y", Pass: 1}
	must(s.AddStep(id, c, st, measure.Reading{WallS: 2, State: "passed", Answer: json.RawMessage(`"text"`)}, 2.5))
	if s.AddStep(id, c, st, measure.Reading{}, 100) == nil {
		t.Error("a step is written twice")
	}
	must(s.AddComparison(id, Comparison{A: c, B: c, Passes: 1, Pair: choice.Pair{Lo: 0.1, N: 12}, Fault: fault.New("sandbox.off", errors.New("x"))}, 0.5))
	must(s.Finish(id, c, api.Answer{TrialID: id, Winner: api.Option{Ranked: api.Ranked{Name: "A"}}}))
	s.Close()

	s = open(t, path)
	w, err = s.Trial(id)
	must(err)
	got := w.Candidates[0].Configs[0]
	if w.State != Done || w.SpentS != 3 || w.EndedAt == "" || w.Machine.Threads != 8 || w.Candidates[0].Paths[0] != "/m/a" || w.Candidates[1].Fault.Code != "model.ctx" {
		t.Errorf("%+v", w)
	}
	if got.StartsOpen != 0 || got.Loaded.LoadS != 3 || got.Body.Settings[0] != "ub/1024" || len(got.Steps) != 1 || got.Steps[0].Item != "x.y" || got.Steps[0].Reading.WallS != 2 || got.Steps[0].Reading.Answer != nil {
		t.Errorf("%+v", got)
	}
	if w.Candidates[0].Spare || !w.Candidates[1].Spare {
		t.Errorf("the second model is the spare: %+v", w.Candidates)
	}
	if w.Comparisons[0].Pair.N != 12 || w.Comparisons[0].Fault.Code != "sandbox.off" || w.Answer.Winner.Name != "A" || w.AnswerID != c {
		t.Errorf("%+v %+v", w.Comparisons, w.Answer)
	}
	last, _ := s.LastDone()
	opened, _ := s.OpenTrial()
	trials, err := s.Trials()
	if last != id || opened != 0 || err != nil || len(trials) != 1 || trials[0].Winner != "A" {
		t.Errorf("%d %d %+v %v", last, opened, trials, err)
	}
	if _, err := s.Trial(99); code(err) != "trial.none" {
		t.Errorf("%v", err)
	}
}

// A need and a trial written before the amount existed: the need takes the advice of this PC, the trial had 2 GiB.
func TestNeedWithoutTheAmount(t *testing.T) {
	s := open(t, filepath.Join(t.TempDir(), "o.db"))
	old := `{"need":"chat","length":"messages","priority":"balanced","shared":true,"formula":"full","test_lang":"fr","processor":false}`
	if err := s.SetSetting("need", json.RawMessage(old)); err != nil {
		t.Fatal(err)
	}
	var need api.Need
	if ok, err := s.Setting("need", &need); !ok || err != nil || !need.Shared || need.KeepMiB != 0 {
		t.Errorf("%+v, %v", need, err)
	}
	id, err := s.CreateTrial(Trial{Need: need}, []models.Offer{{ID: "a"}}, 1, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.exec("UPDATE trial SET need=? WHERE id=?", old, id); err != nil {
		t.Fatal(err)
	}
	if w, err := s.Trial(id); err != nil || w.Need.KeepMiB != 2048 {
		t.Errorf("%+v, %v", w.Need, err)
	}
}
