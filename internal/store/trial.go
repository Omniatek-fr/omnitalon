package store

import (
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/ncruces/go-sqlite3"

	"github.com/Omniatek-fr/omnitalon/internal/api"
	"github.com/Omniatek-fr/omnitalon/internal/choice"
	"github.com/Omniatek-fr/omnitalon/internal/fault"
	"github.com/Omniatek-fr/omnitalon/internal/hardware"
	"github.com/Omniatek-fr/omnitalon/internal/measure"
	"github.com/Omniatek-fr/omnitalon/internal/models"
)

// States of a trial.
const (
	Running   = "running"
	Paused    = "paused"
	Done      = "done"
	Abandoned = "abandoned"
	Failed    = "failed"
)

type Trial struct {
	ID          int64
	State       string
	Need        api.Need
	Ctx         int
	BankVersion string
	BankPrint   string
	ListDate    string
	Machine     hardware.Machine // at the start
	BudgetS     int              // 0: no limit
	SpentS      float64          // testing, downloads excluded
	CreatedAt   string
	EndedAt     string
	Fault       *fault.Fault
}

type Candidate struct {
	ID      int64
	ModelID string
	Rank    int
	Offer   models.Offer
	Paths   []string // nil until the files are there
	Fault   *fault.Fault
	Spare   bool     // tried only when those before it do not suit
	Configs []Config // oldest first
}

type Config struct {
	ID         int64
	Stage, Key string
	Body       measure.Config
	Loaded     *measure.Loaded
	Fault      *fault.Fault
	StartsOpen int
	Steps      []Step // oldest first
}

type Step struct {
	measure.Step
	Reading measure.Reading // without the text of the answer
}

// Comparison is a pair of configurations, or the reason why it could not be computed.
type Comparison struct {
	A, B   int64
	Passes int
	Pair   choice.Pair
	Fault  *fault.Fault
}

// Whole is a trial with everything it holds.
type Whole struct {
	Trial
	Candidates  []Candidate // by rank
	Comparisons []Comparison
	Answer      *api.Answer
	AnswerID    int64 // configuration of the answer
}

const trialColumns = "id, state, need, ctx, bank_version, bank_print, list_date, machine, budget_s, spent_s, created_at, ended_at, fault"

func scanTrial(scan func(...any) error, more ...any) (Trial, error) {
	var t Trial
	var need, machine string
	var ended, flt sql.NullString
	err := scan(append([]any{&t.ID, &t.State, &need, &t.Ctx, &t.BankVersion, &t.BankPrint, &t.ListDate, &machine, &t.BudgetS,
		&t.SpentS, &t.CreatedAt, &ended, &flt}, more...)...)
	if err != nil {
		return t, err
	}
	t.EndedAt = ended.String
	err = errors.Join(json.Unmarshal([]byte(need), &t.Need), json.Unmarshal([]byte(machine), &t.Machine), read(flt, &t.Fault))
	if t.Need.Shared && t.Need.KeepMiB == 0 {
		t.Need.KeepMiB = 2048 // the trial is older than the amount, which was this one on every PC
	}
	return t, err
}

// CreateTrial writes a running trial and its candidates, in the order given. The last ones, after the first tried, are spares.
// faults holds, by model, the reason to put one aside at once. Another trial still open is the fault "trial.open".
func (s *Store) CreateTrial(t Trial, offers []models.Offer, tried int, faults map[string]*fault.Fault) (int64, error) {
	var id int64
	err := s.write(func(tx *sql.Tx) error {
		need, err := json.Marshal(t.Need)
		if err != nil {
			return err
		}
		machine, err := json.Marshal(t.Machine)
		if err != nil {
			return err
		}
		res, err := tx.Exec(`INSERT INTO trial(state, need, ctx, priority, shared, formula, test_lang, bank_version, bank_print,
			list_date, machine, budget_s, created_at) VALUES('running',?,?,?,?,?,?,?,?,?,?,?,?)`,
			string(need), t.Ctx, t.Need.Priority, t.Need.Shared, t.Need.Formula, t.Need.TestLang, t.BankVersion, t.BankPrint,
			t.ListDate, string(machine), t.BudgetS, now())
		if errors.Is(err, sqlite3.CONSTRAINT_UNIQUE) {
			return fault.New("trial.open", err)
		}
		if err != nil {
			return err
		}
		if id, err = res.LastInsertId(); err != nil {
			return err
		}
		for i, o := range offers {
			offer, err := json.Marshal(o)
			if err != nil {
				return err
			}
			flt, err := text(faults[o.ID])
			if err != nil {
				return err
			}
			if err := exec(tx, "INSERT INTO candidate(trial_id, model_id, rank, offer, fault, spare) VALUES(?,?,?,?,?,?)", id, o.ID, i+1, string(offer), flt, i >= tried); err != nil {
				return err
			}
		}
		return nil
	})
	return id, err
}

// Trials lists every trial, the last one first, with the name of the winner.
func (s *Store) Trials() ([]api.Trial, error) {
	rows, err := s.db.Query("SELECT " + trialColumns + `, (SELECT json_extract(body, '$.winner.name') FROM answer WHERE trial_id=trial.id)
		FROM trial ORDER BY id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []api.Trial{}
	for rows.Next() {
		var winner sql.NullString
		t, err := scanTrial(rows.Scan, &winner)
		if err != nil {
			return nil, err
		}
		out = append(out, api.Trial{ID: t.ID, At: t.CreatedAt, State: t.State, Need: t.Need, Winner: winner.String})
	}
	return out, rows.Err()
}

func (s *Store) id(query string) (int64, error) {
	var id int64
	err := s.db.QueryRow(query).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return id, err
}

// OpenTrial gives the trial that is running or paused, 0 when there is none.
func (s *Store) OpenTrial() (int64, error) {
	return s.id("SELECT id FROM trial WHERE state IN('running','paused')")
}

// LastDone gives the last trial with an answer, 0 when there is none.
func (s *Store) LastDone() (int64, error) {
	return s.id("SELECT id FROM trial WHERE state='done' ORDER BY id DESC LIMIT 1")
}

// Trial reads everything a trial holds. A trial that does not exist is the fault "trial.none".
func (s *Store) Trial(id int64) (Whole, error) {
	var w Whole
	tx, err := s.db.Begin() // everything from the same moment
	if err != nil {
		return w, err
	}
	defer tx.Rollback()

	w.Trial, err = scanTrial(tx.QueryRow("SELECT "+trialColumns+" FROM trial WHERE id=?", id).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return w, fault.New("trial.none", nil)
	}
	if err != nil {
		return w, err
	}
	each := func(query string, scan func(*sql.Rows) error) error {
		rows, err := tx.Query(query, id)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			if err := scan(rows); err != nil {
				return err
			}
		}
		return rows.Err()
	}

	cands := map[int64]int{}
	err = each("SELECT id, model_id, rank, offer, paths, fault, spare FROM candidate WHERE trial_id=? ORDER BY rank", func(rows *sql.Rows) error {
		var c Candidate
		var offer string
		var paths, flt sql.NullString
		if err := rows.Scan(&c.ID, &c.ModelID, &c.Rank, &offer, &paths, &flt, &c.Spare); err != nil {
			return err
		}
		cands[c.ID] = len(w.Candidates)
		err := errors.Join(json.Unmarshal([]byte(offer), &c.Offer), read(paths, &c.Paths), read(flt, &c.Fault))
		w.Candidates = append(w.Candidates, c)
		return err
	})
	if err != nil {
		return w, err
	}

	configs := map[int64][2]int{}
	err = each(`SELECT config.id, candidate_id, stage, key, body, loaded, config.fault, starts_open FROM config
		JOIN candidate ON candidate.id=candidate_id WHERE trial_id=? ORDER BY config.id`, func(rows *sql.Rows) error {
		var c Config
		var cand int64
		var body string
		var loaded, flt sql.NullString
		if err := rows.Scan(&c.ID, &cand, &c.Stage, &c.Key, &body, &loaded, &flt, &c.StartsOpen); err != nil {
			return err
		}
		list := &w.Candidates[cands[cand]].Configs
		configs[c.ID] = [2]int{cands[cand], len(*list)}
		err := errors.Join(json.Unmarshal([]byte(body), &c.Body), read(loaded, &c.Loaded), read(flt, &c.Fault))
		*list = append(*list, c)
		return err
	})
	if err != nil {
		return w, err
	}

	err = each(`SELECT config_id, step.stage, kind, item, pass, json_remove(reading, '$.answer') FROM step
		JOIN config ON config.id=config_id JOIN candidate ON candidate.id=candidate_id WHERE trial_id=? ORDER BY step.id`, func(rows *sql.Rows) error {
		var st Step
		var config int64
		var reading string
		if err := rows.Scan(&config, &st.Stage, &st.Kind, &st.Item, &st.Pass, &reading); err != nil {
			return err
		}
		at := configs[config]
		steps := &w.Candidates[at[0]].Configs[at[1]].Steps
		st.Lang = w.Need.TestLang
		err := json.Unmarshal([]byte(reading), &st.Reading)
		*steps = append(*steps, st)
		return err
	})
	if err != nil {
		return w, err
	}

	err = each("SELECT a, b, passes, body, fault FROM comparison WHERE trial_id=? ORDER BY id", func(rows *sql.Rows) error {
		var c Comparison
		var body string
		var flt sql.NullString
		if err := rows.Scan(&c.A, &c.B, &c.Passes, &body, &flt); err != nil {
			return err
		}
		err := errors.Join(json.Unmarshal([]byte(body), &c.Pair), read(flt, &c.Fault))
		w.Comparisons = append(w.Comparisons, c)
		return err
	})
	if err != nil {
		return w, err
	}

	err = each("SELECT coalesce(config_id, 0), body FROM answer WHERE trial_id=?", func(rows *sql.Rows) error {
		var body string
		if err := rows.Scan(&w.AnswerID, &body); err != nil {
			return err
		}
		err := json.Unmarshal([]byte(body), &w.Answer)
		if w.Answer != nil {
			w.Answer.Need.KeepMiB = w.Need.KeepMiB // for a trial older than the amount
		}
		return err
	})
	return w, err
}

// SetState changes the state of a trial. flt is the reason of a pause or of a failure, nil otherwise.
func (s *Store) SetState(id int64, state string, flt *fault.Fault) error {
	why, err := text(flt)
	if err != nil {
		return err
	}
	var ended any
	if state != Running && state != Paused {
		ended = now()
	}
	return s.exec("UPDATE trial SET state=?, fault=?, ended_at=? WHERE id=?", state, why, ended, id)
}

// SetPaths records that the files of a candidate are there, and those that the program downloaded.
func (s *Store) SetPaths(candidate int64, paths []string, ours []File) error {
	list, err := text(paths)
	if err != nil {
		return err
	}
	return s.write(func(tx *sql.Tx) error {
		for _, f := range ours {
			if err := addFile(tx, f); err != nil {
				return err
			}
		}
		return exec(tx, "UPDATE candidate SET paths=? WHERE id=?", list, candidate)
	})
}

// SetCandidateFault puts a model aside.
func (s *Store) SetCandidateFault(candidate int64, flt *fault.Fault) error {
	why, err := text(flt)
	if err != nil {
		return err
	}
	return s.exec("UPDATE candidate SET fault=? WHERE id=?", why, candidate)
}

// CountStart counts a start of a configuration that comes for the first time or again, and gives its id. The count is on the
// disk when this returns: a start that freezes the PC stays counted.
func (s *Store) CountStart(candidate int64, stage, key string, body measure.Config) (id int64, err error) {
	b, err := json.Marshal(body)
	if err != nil {
		return 0, err
	}
	err = s.write(func(tx *sql.Tx) error {
		return tx.QueryRow(`INSERT INTO config(candidate_id, stage, key, body, starts_open) VALUES(?,?,?,?,1)
			ON CONFLICT DO UPDATE SET starts_open=starts_open+1 RETURNING id`, candidate, stage, key, string(b)).Scan(&id)
	})
	return id, err
}

// UncountStart forgets a start that ended for a reason of ours: a stop asked by the user, a PC that slept.
func (s *Store) UncountStart(config int64) error {
	return s.exec("UPDATE config SET starts_open=max(0, starts_open-1) WHERE id=?", config)
}

func (s *Store) SetLoaded(config int64, l measure.Loaded) error {
	b, err := text(l)
	if err != nil {
		return err
	}
	return s.exec("UPDATE config SET loaded=? WHERE id=?", b, config)
}

// SetConfigFault puts a configuration aside. spentS is the testing time it took.
func (s *Store) SetConfigFault(trial, config int64, flt *fault.Fault, spentS float64) error {
	why, err := text(flt)
	if err != nil {
		return err
	}
	return s.write(func(tx *sql.Tx) error {
		return errors.Join(exec(tx, "UPDATE config SET fault=? WHERE id=?", why, config), spend(tx, trial, spentS))
	})
}

func spend(tx *sql.Tx, trial int64, seconds float64) error {
	return exec(tx, "UPDATE trial SET spent_s=spent_s+? WHERE id=?", seconds, trial)
}

// AddStep writes a step that was played to its end, and clears the count of the starts.
func (s *Store) AddStep(trial, config int64, st measure.Step, r measure.Reading, spentS float64) error {
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	return s.write(func(tx *sql.Tx) error {
		return errors.Join(
			exec(tx, "INSERT INTO step(config_id, stage, kind, item, pass, at, reading) VALUES(?,?,?,?,?,?,?)", config, st.Stage, st.Kind, st.Item, st.Pass, now(), string(b)),
			exec(tx, "UPDATE config SET starts_open=0 WHERE id=?", config),
			spend(tx, trial, spentS))
	})
}

func (s *Store) AddComparison(trial int64, c Comparison, spentS float64) error {
	body, err := json.Marshal(c.Pair)
	if err != nil {
		return err
	}
	why, err := text(c.Fault)
	if err != nil {
		return err
	}
	return s.write(func(tx *sql.Tx) error {
		return errors.Join(
			exec(tx, "INSERT INTO comparison(trial_id, a, b, passes, body, fault) VALUES(?,?,?,?,?,?)", trial, c.A, c.B, c.Passes, string(body), why),
			spend(tx, trial, spentS))
	})
}

// Finish writes the answer, once, and ends the trial.
func (s *Store) Finish(trial, config int64, a api.Answer) error {
	body, err := json.Marshal(a)
	if err != nil {
		return err
	}
	return s.write(func(tx *sql.Tx) error {
		return errors.Join(
			exec(tx, "INSERT INTO answer VALUES(?,?,?,?)", trial, config, string(body), now()),
			exec(tx, "UPDATE trial SET state='done', fault=NULL, ended_at=? WHERE id=?", now(), trial))
	})
}
