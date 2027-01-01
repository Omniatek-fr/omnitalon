package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"time"

	"github.com/Omniatek-fr/omnitalon/internal/api"
	"github.com/Omniatek-fr/omnitalon/internal/fault"
	"github.com/Omniatek-fr/omnitalon/internal/measure"
	"github.com/Omniatek-fr/omnitalon/internal/models"
	"github.com/Omniatek-fr/omnitalon/internal/sandbox"
	"github.com/Omniatek-fr/omnitalon/internal/trial"
)

// Calibration asks questions of the bank to one model, without a trial: it tells the authors how hard they really are.
type Calibration struct {
	Model   string `json:"model"`
	Lang    string `json:"lang"`
	Ctx     int    `json:"ctx"`
	Think   bool   `json:"think"`
	Version string `json:"bank_version"`
	Print   string `json:"bank_print"`
	Engine  string `json:"engine"`
	Variant string `json:"variant"`

	Questions []Asked `json:"questions"`
}

// Asked is the result of a question.
type Asked struct {
	ID          string          `json:"id"`
	Family      string          `json:"family"`
	Level       string          `json:"level"`
	State       sandbox.State   `json:"state"`
	Partial     *float64        `json:"partial"`
	Detail      string          `json:"detail,omitempty"`
	Cut         bool            `json:"cut"`
	WallS       float64         `json:"wall_s"`
	ReadTokens  int             `json:"read_tokens"`
	WriteTokens int             `json:"write_tokens"`
	Answer      json.RawMessage `json:"answer,omitempty"`
	Fault       *fault.Fault    `json:"fault,omitempty"`
}

// Calibrate asks every question, or those of a need when it is not empty, once. path receives the result after each question: the
// same call goes on from there. It is for a command line that holds the lock; no trial may run.
func (a *App) Calibrate(ctx context.Context, model, need, lang string, ctxTokens int, think bool, path string, say func(string)) (Calibration, error) {
	c := Calibration{Lang: lang, Ctx: ctxTokens, Think: think, Version: a.bank.Version, Print: a.bank.Fingerprint(lang), Engine: EngineName, Questions: []Asked{}}
	offer, err := a.offer(model)
	if err != nil {
		return c, err
	}
	c.Model = offer.ID
	var before Calibration
	if b, err := os.ReadFile(path); err == nil {
		if err := json.Unmarshal(b, &before); err != nil {
			return c, fmt.Errorf("%s is not a result of this command: %w", path, err)
		}
		if before.Model != c.Model || before.Lang != c.Lang || before.Ctx != c.Ctx || before.Think != c.Think || before.Print != c.Print {
			return c, fmt.Errorf("%s holds another calibration: give another file", path)
		}
		c.Questions = before.Questions
	}

	list := a.bank.Questions
	if need != "" {
		list = a.bank.ForNeed(need)
	}
	if len(list) == 0 {
		return c, errors.New("the bank has no question")
	}
	quiet := trial.Progress(func(int64, int64, int64) {})
	m := a.machine(ctx, 0)
	for _, v := range a.variants(m) {
		say("engine " + v)
		if _, err = a.install(ctx, v, quiet); err == nil {
			err = a.prove(ctx, v)
		}
		if err == nil {
			c.Variant = v
			break
		}
		say(fmt.Sprintf("engine %s: %v", v, err))
	}
	if err != nil {
		return c, err
	}
	said := time.Now()
	paths, ours, err := a.download(ctx, offer, func(done, total, _ int64) {
		if time.Since(said) > 5*time.Second {
			said = time.Now()
			say(fmt.Sprintf("download %d / %d MiB", done>>20, total>>20))
		}
	})
	if err != nil {
		return c, err
	}
	if err := a.record(offer, paths, ours); err != nil {
		return c, err
	}
	keep := trial.KeepMiB(api.Need{}, m)
	loaded, err := a.bench.Load(ctx, measure.Config{ModelID: offer.ID, Files: paths, Variant: c.Variant, Ctx: ctxTokens, Think: think, Sampling: offer.Sampling,
		KeepMiB: keep, FitMiB: models.FitTarget(m, keep)})
	if err != nil {
		return c, err
	}
	defer a.bench.Close()
	where := "on the processor"
	if loaded.OnCard {
		where = fmt.Sprintf("%d of %d layers on the card", loaded.CardLayers, loaded.TotalLayers)
	}
	say(fmt.Sprintf("loaded in %.0f s, %s", loaded.LoadS, where))

	for i, q := range list {
		if slices.ContainsFunc(c.Questions, func(x Asked) bool { return x.ID == q.ID }) {
			continue
		}
		r, err := a.bench.Play(ctx, measure.Step{Stage: measure.Quality, Kind: measure.Question, Item: q.ID, Pass: 1, Lang: lang})
		if err != nil {
			return c, err
		}
		c.Questions = append(c.Questions, Asked{ID: q.ID, Family: q.Family, Level: q.Level, State: r.State, Partial: r.Partial, Detail: r.Detail,
			Cut: r.Cut, WallS: r.WallS, ReadTokens: r.ReadTokens, WriteTokens: r.WriteTokens, Answer: r.Answer, Fault: r.Fault})
		say(fmt.Sprintf("%d/%d %s %s %s, %.0f s", i+1, len(list), q.ID, q.Level, r.State, r.WallS))
		if err := writeJSON(path, c); err != nil {
			return c, err
		}
	}
	return c, nil
}

// offer finds a model by its id in the list, or by the path of a file.
func (a *App) offer(model string) (models.Offer, error) {
	if i := slices.IndexFunc(a.offers, func(o models.Offer) bool { return o.ID == model }); i >= 0 {
		return a.offers[i], nil
	}
	f, err := models.Find(model)
	if err != nil {
		return models.Offer{}, fmt.Errorf("%q is not a model of the list nor a GGUF file: %w", model, err)
	}
	c := a.changes()
	if !slices.Contains(c.Added, f.Paths[0]) {
		c.Added = append(c.Added, f.Paths[0])
	}
	return f.Offer, a.store.SetSetting(keyChanges, c)
}

// record writes in the store the files that were downloaded, so that they can be deleted one day.
func (a *App) record(o models.Offer, paths []string, ours bool) error {
	if !ours {
		return nil
	}
	for i, f := range o.Files {
		if err := a.store.AddFile(storeFile{Path: paths[i], ModelID: o.ID, SHA256: f.SHA256, Size: f.Size}); err != nil {
			return err
		}
	}
	return nil
}

func writeJSON(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err == nil {
		err = os.WriteFile(path+".tmp", append(b, '\n'), 0o644)
	}
	if err == nil {
		err = os.Rename(path+".tmp", path)
	}
	return err
}

// Only keeps for the next plan the models given on the command line: ids of the list, or files.
func (a *App) Only(names []string) error {
	keep := map[string]bool{}
	for _, o := range a.offers {
		keep[o.ID] = false
	}
	for _, name := range names {
		o, err := a.offer(name)
		if err != nil {
			return err
		}
		keep[o.ID] = true
	}
	c := a.changes()
	c.Keep = keep
	return a.store.SetSetting(keyChanges, c)
}
