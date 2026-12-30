package trial

import (
	"fmt"
	"testing"

	"github.com/Omniatek-fr/omnitalon/internal/api"
	"github.com/Omniatek-fr/omnitalon/internal/measure"
	"github.com/Omniatek-fr/omnitalon/internal/store"
)

// The bank has 36 questions of a family and 24 of another one; the short list begins with 7 of the first.
func TestOutlasts(t *testing.T) {
	bank := Bank{Families: map[string]string{}}
	for i := range 60 {
		id := fmt.Sprintf("q%d", i)
		bank.All = append(bank.All, id)
		if bank.Families[id] = "reasoning"; i >= 36 {
			bank.Families[id] = "knowledge"
		}
	}
	steps := func(walls ...float64) (out []store.Step) {
		for i, v := range walls {
			id := bank.All[i]
			if i >= 7 {
				id = bank.All[36+i]
			}
			out = append(out, store.Step{Step: measure.Step{Stage: measure.Triage, Kind: measure.Question, Item: id, Pass: 1}, Reading: measure.Reading{WallS: v}})
		}
		return out
	}
	for _, c := range []struct {
		name    string
		formula string
		walls   []float64
		long    bool
	}{
		{"three questions say nothing", "full", []float64{500, 500, 500}, false},
		{"36 long questions are enough", "full", []float64{101, 101, 101, 101}, true},
		{"36 questions of 70 s fit", "full", []float64{70, 70, 70, 70}, false},
		{"70 s, and 20 s for the other family", "full", []float64{70, 70, 70, 70, 70, 70, 70, 20, 20, 20, 20, 20}, false},
		{"70 s for both", "full", []float64{70, 70, 70, 70, 70, 70, 70, 70}, true},
		{"two slow answers out of four", "full", []float64{10, 10, 161, 161}, false},
		{"an answer that never ended", "full", []float64{20, 20, 3000, 20}, false},
		{"night", "night", []float64{500, 500, 500, 500}, false},
		{"express", "express", []float64{500, 500, 500, 500}, false},
	} {
		s := &study{View: View{Bank: bank, Whole: store.Whole{Trial: store.Trial{Need: api.Need{Formula: c.formula}, BudgetS: 3600}}}}
		row := &store.Config{Steps: steps(c.walls...)}
		if minutes, long := s.outlasts(row); long != c.long || long && minutes < 60 {
			t.Errorf("%s: %v, %d min", c.name, long, minutes)
		}
		// A model that began the questions of the quality is a finalist: a trial of an older version keeps its winner.
		row.Steps = append(row.Steps, store.Step{Step: measure.Step{Stage: measure.Quality, Kind: measure.Question, Item: bank.All[30], Pass: 1}})
		if _, long := s.long(&model{row: row}); long {
			t.Errorf("%s: a finalist is put aside", c.name)
		}
	}
}
