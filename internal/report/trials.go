package report

import (
	"cmp"
	"context"
	"encoding/json"
	"strings"

	"github.com/Omniatek-fr/omnitalon/internal/store"
)

const (
	wholeTrials = 3  // written with every step
	namedTrials = 20 // written in one line
)

func (s Source) trials(ctx context.Context, n *notes) {
	if s.Store == nil {
		n.line("no database")
		return
	}
	list, err := s.Store.Trials()
	if err != nil {
		n.line("error: %v", err)
	}
	if len(list) == 0 && err == nil {
		n.line("no trial yet")
	}
	for _, t := range list[:min(len(list), namedTrials)] {
		n.line("trial %d, %s, %s, %s", t.ID, t.At, t.State, oneLine(t.Need))
	}
	for _, t := range list[:min(len(list), wholeTrials)] {
		if ctx.Err() != nil {
			return
		}
		w, err := s.Store.Trial(t.ID)
		n.line("\n== trial %d", t.ID)
		if err != nil {
			n.line("error: %v", err)
		}
		if w.ID != 0 {
			n.trial(w)
		}
	}
}

func (n *notes) trial(w store.Whole) {
	n.line("%s, from %s to %s, %.0f s of tests, limit %d s", w.State, w.CreatedAt, orNone(w.EndedAt, "now"), w.SpentS, w.BudgetS)
	if w.Fault != nil {
		n.line("fault %s", w.Fault.Line())
	}
	n.line("need %s, context %d, questions %s, list of models %s", oneLine(w.Need), w.Ctx, w.BankVersion, w.ListDate)
	n.line("PC at the start: %s", w.Machine.Line())
	for _, c := range w.Candidates {
		state := "no file yet"
		if c.Paths != nil {
			state = "files there"
		}
		if c.Spare {
			state += ", spare"
		}
		n.line("model %s, %s %s, %d MiB, %s", c.ModelID, c.Offer.Name, c.Offer.Quant, c.Offer.WeightsMiB(), state)
		if c.Fault != nil {
			n.line("  fault %s", c.Fault.Line())
		}
		for _, row := range c.Configs {
			n.line("  configuration %d, %s: %s, args %q, %d MiB left to the other programs, fit target %d, %d starts without a result", row.ID, row.Stage, row.Body.Line(), row.Body.Args, row.Body.KeepMiB, cmp.Or(row.Body.FitMiB, row.Body.KeepMiB), row.StartsOpen)
			if row.Loaded != nil {
				n.line("    %s\n    command %s", row.Loaded.Line(), strings.Join(row.Loaded.Command, " "))
			}
			if row.Fault != nil {
				n.line("    fault %s", row.Fault.Line())
			}
			for _, st := range row.Steps {
				n.line("    %s: %s", st.Line(), st.Reading.Line())
			}
		}
	}
	for _, c := range w.Comparisons {
		n.line("comparison of %d and %d, %d passes: %+v", c.A, c.B, c.Passes, c.Pair)
		if c.Fault != nil {
			n.line("  fault %s", c.Fault.Line())
		}
	}
	if a := w.Answer; a != nil {
		n.line("answer: configuration %d, %s, on %s, %.1f read and %.1f written tokens/s, score %.2f of %d questions, gain %.1f %%", w.AnswerID,
			a.Winner.Model, a.Winner.Where, a.Winner.ReadTPS, a.Winner.WriteTPS, a.Winner.Score, a.Winner.Asked, a.GainPct)
		for _, f := range a.Notes {
			n.line("  note %s", f.Line())
		}
	}
}

func oneLine(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return err.Error()
	}
	return string(b)
}
