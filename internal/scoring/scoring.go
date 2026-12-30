// Package scoring gives the answers of the models the same scores as the reference set: the Python scorers run in the
// sandbox, and the code and the queries of the answers run there too, apart from them.
package scoring

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/Omniatek-fr/omnitalon/internal/sandbox"
)

// Item is one answer to one question.
type Item struct {
	ID       string          `json:"id"`
	Category string          `json:"category"`
	Task     json.RawMessage `json:"task"`   // {"id","prompt","source","check"}
	Answer   json.RawMessage `json:"answer"` // string, or list of turns for "tools"
}

// Verdict is the score of one answer. Partial is nil when State is Unscored.
type Verdict struct {
	ID      string        `json:"id"`
	State   sandbox.State `json:"state"`
	Partial *float64      `json:"partial"`
	Detail  string        `json:"detail"`
}

const (
	maxRounds     = 3 // a "sql" answer needs the most: its query, the reference query, the score
	maxBatchItems = 200
	groupItems    = 16
	maxBatchBytes = 1 << 20 // the requests for runs repeat a part of the batch, and the output of the kernel is bounded
	maxLog        = 1500    // characters: the scorers read no more of a log

	pythonTimeFactor = 1.5 // Python is slower in WebAssembly
)

// These are variables for the tests.
var (
	batchTimeout = 120 * time.Second
	groupTimeout = 5 * time.Second // a part of a batch that failed
	aloneTimeout = 20 * time.Second
	retryBudget  = 5 * time.Minute // all that is scored again in one call of Score
)

var errBudget = errors.New("le temps prévu pour reprendre la notation est épuisé")

//go:embed py/*.py
var pyFiles embed.FS

var kernelFiles = func() map[string][]byte {
	entries, err := pyFiles.ReadDir("py")
	if err != nil {
		panic(err)
	}
	files := map[string][]byte{}
	for _, entry := range entries {
		if files[entry.Name()], err = pyFiles.ReadFile("py/" + entry.Name()); err != nil {
			panic(err)
		}
	}
	return files
}()

type (
	// entry is an answer as the kernel reads it, with the results of the runs made for it.
	entry struct {
		Task    json.RawMessage `json:"task"`
		Answer  json.RawMessage `json:"answer"`
		Results []result        `json:"results"`
	}
	result struct {
		Passed bool            `json:"passed"`
		Log    string          `json:"log"`
		Rows   json.RawMessage `json:"rows,omitempty"`
	}
	run struct {
		Kind    string  `json:"kind"`
		Code    string  `json:"code"`
		Tests   string  `json:"tests"`
		Setup   string  `json:"setup"`
		Timeout float64 `json:"timeout"` // seconds
	}
	// scored is what is known of an entry: a score, a run to make, or why it could not be judged.
	scored struct {
		Pass    *bool    `json:"pass"`
		Partial *float64 `json:"partial"`
		Detail  string   `json:"detail"`
		Run     *run     `json:"run"`
		Error   string   `json:"error"`
	}
)

// Score gives one verdict per item, in the same order. An answer that the sandbox could not judge is Unscored, never
// Failed, nor is one that the scorers have no memory for on this PC. An answer that stops the scorers, which score another
// one right after, is Failed. The error is for an item that is not valid JSON and for a context that has ended.
func Score(ctx context.Context, b *sandbox.Box, items []Item) ([]Verdict, error) {
	verdicts := make([]Verdict, len(items))
	entries := make([]entry, len(items))
	pending := make([]int, len(items))
	for i, item := range items {
		verdicts[i] = Verdict{ID: item.ID, State: sandbox.Unscored}
		entries[i] = entry{Task: item.Task, Answer: item.Answer, Results: []result{}}
		pending[i] = i
	}
	late := map[int]bool{} // the run of the answer took too long
	kernel := &kernel{box: b, retryLeft: retryBudget}

	for range maxRounds {
		replies, err := kernel.scoreEntries(ctx, entries, pending)
		if err != nil {
			return nil, err
		}
		var next []int
		for k, i := range pending {
			reply, v := replies[k], &verdicts[i]
			switch {
			case reply.Run != nil:
				v.Detail = "trop d'exécutions demandées" // replaced by the next round
				res, state := execute(ctx, b, *reply.Run)
				// The second query is the one of the question: when it does not run, the answer is not at fault.
				ours := reply.Run.Kind == "sql" && len(entries[i].Results) == 1
				if state == sandbox.Unscored || ours && state != sandbox.Passed {
					v.Detail = res.Log
					continue
				}
				late[i] = state == sandbox.TimedOut
				entries[i].Results = append(entries[i].Results, res)
				next = append(next, i)
			case reply.Pass == nil:
				v.Detail = reply.Error + reply.Detail // a question for a judge has no score, only a detail
			default:
				v.State, v.Partial, v.Detail = sandbox.Failed, reply.Partial, reply.Detail
				if *reply.Pass {
					v.State = sandbox.Passed
				} else if late[i] {
					v.State = sandbox.TimedOut
				}
			}
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if pending = next; len(pending) == 0 {
			break
		}
	}
	return verdicts, nil
}

// kernel scores the answers of one call of Score.
type kernel struct {
	box       *sandbox.Box
	retryLeft time.Duration // what is left of retryBudget
}

// scoreEntries gives one reply per index of pending.
func (k *kernel) scoreEntries(ctx context.Context, entries []entry, pending []int) ([]scored, error) {
	var replies []scored
	var batch []string
	size := 0
	flush := func() {
		if len(batch) > 0 {
			replies = append(replies, k.scoreBatch(ctx, batch)...)
		}
		batch, size = nil, 0
	}
	for _, i := range pending {
		line, err := json.Marshal(entries[i])
		if err != nil {
			return nil, fmt.Errorf("réponse %d : %w", i+1, err)
		}
		if len(batch) == maxBatchItems || size+len(line) > maxBatchBytes {
			flush()
		}
		batch, size = append(batch, string(line)), size+len(line)
	}
	flush()
	return replies, nil
}

// scoreBatch gives one reply per answer, whatever happens to the scorers. One answer can stop them, by a crash or by hours
// of work: a batch that fails is scored again by small groups, then one by one in the groups that fail too.
//
// The time of one call of Score is bounded, apart from the starts of the child and from the runs. A batch with an answer
// that never ends takes 120 s, then at least 40 s of the 5 minutes of retryBudget: 8 such batches spend it, in about 22
// minutes. Each later batch takes 20 s at most.
func (k *kernel) scoreBatch(ctx context.Context, batch []string) []scored {
	limit := batchTimeout
	if k.retryLeft <= 0 {
		limit = min(limit, aloneTimeout) // nothing would be scored again: do not wait for long
	}
	replies, err := k.score(ctx, batch, limit)
	if err == nil {
		return replies
	}
	replies = nil
	for group := range slices.Chunk(batch, groupItems) {
		if len(group) < len(batch) && k.noMoreTries(ctx, err) == nil {
			good, groupErr := k.again(ctx, group, groupTimeout)
			if groupErr == nil {
				replies = append(replies, good...)
				continue
			}
			err = groupErr
		}
		for _, answer := range group {
			var reply scored
			reply, err = k.scoreAlone(ctx, answer, err)
			replies = append(replies, reply)
		}
	}
	return replies
}

// noMoreTries tells why nothing more can be scored after err. It is nil when one of the answers may be the only cause.
func (k *kernel) noMoreTries(ctx context.Context, err error) error {
	switch {
	case !errors.Is(err, sandbox.ErrProgram) && !errors.Is(err, sandbox.ErrMemory):
		return err
	case ctx.Err() != nil:
		return ctx.Err()
	case k.retryLeft <= 0:
		return errBudget
	}
	return nil
}

// probe is an answer that the scorers accept, unless they do not work.
const probe = `{"task":{"check":{"type":"number","answer":1}},"answer":"ANSWER: 1","results":[]}`

// scoreAlone scores one answer of a group that failed with err. The error returned is the one to give for the next answer.
func (k *kernel) scoreAlone(ctx context.Context, answer string, err error) (scored, error) {
	if reason := k.noMoreTries(ctx, err); reason != nil {
		return scored{Error: reason.Error()}, reason
	}
	for try := 1; ; try++ {
		replies, aloneErr := k.again(ctx, []string{answer}, aloneTimeout)
		if aloneErr == nil {
			return replies[0], err
		}
		greedy := errors.Is(aloneErr, sandbox.ErrMemory)
		if !greedy && !errors.Is(aloneErr, sandbox.ErrProgram) || !k.scorersWork(ctx) {
			broken := fmt.Errorf("la notation ne fonctionne pas : %v", aloneErr) // not ErrProgram: this ends the tries
			return scored{Error: broken.Error()}, broken
		}
		if greedy { // the PC lacks memory for this answer only, and the answer is not wrong for that
			return scored{Error: aloneErr.Error()}, err
		}
		// A child stopped once may have been stopped from outside: the answer has a second chance.
		if try == 2 || !errors.Is(aloneErr, sandbox.ErrStopped) {
			pass, partial := false, 0.0
			detail := fmt.Sprintf("cette réponse arrête la notation : %.500s", aloneErr)
			return scored{Pass: &pass, Partial: &partial, Detail: detail}, err
		}
		if reason := k.noMoreTries(ctx, err); reason != nil {
			return scored{Error: reason.Error()}, reason
		}
	}
}

func (k *kernel) scorersWork(ctx context.Context) bool {
	replies, err := k.again(ctx, []string{probe}, aloneTimeout)
	return err == nil && replies[0].Pass != nil && *replies[0].Pass
}

// again is score within retryBudget.
func (k *kernel) again(ctx context.Context, batch []string, timeout time.Duration) ([]scored, error) {
	begin := time.Now()
	defer func() { k.retryLeft -= time.Since(begin) }()
	return k.score(ctx, batch, timeout)
}

func (k *kernel) score(ctx context.Context, batch []string, timeout time.Duration) ([]scored, error) {
	var replies []scored
	err := callKernel(ctx, k.box, map[string]any{"answers": batch}, &replies, timeout)
	if err == nil && len(replies) != len(batch) {
		err = fmt.Errorf("%d notes pour %d réponses", len(replies), len(batch))
	}
	return replies, err
}

func callKernel(ctx context.Context, b *sandbox.Box, in, out any, timeout time.Duration) error {
	stdin, err := json.Marshal(in)
	if err != nil {
		return err
	}
	stdout, err := b.Kernel(ctx, kernelFiles, "kernel.py", stdin, timeout)
	if err != nil {
		return err
	}
	return json.Unmarshal(stdout, out)
}

func execute(ctx context.Context, b *sandbox.Box, r run) (result, sandbox.State) {
	timeout := time.Duration(r.Timeout * float64(time.Second))
	switch r.Kind {
	case "python":
		res := b.Python(ctx, r.Code, r.Tests, time.Duration(pythonTimeFactor*float64(timeout)))
		log := []rune(res.Log)
		return result{Passed: res.State == sandbox.Passed, Log: string(log[max(0, len(log)-maxLog):])}, res.State
	case "sql":
		res := b.SQL(ctx, r.Setup, r.Code, timeout)
		rows, err := res.JSON()
		if err != nil {
			return result{Log: err.Error()}, sandbox.Unscored
		}
		return result{Passed: res.State == sandbox.Passed, Log: res.Err, Rows: rows}, res.State
	}
	return result{Log: fmt.Sprintf("exécution inconnue : %q", r.Kind)}, sandbox.Unscored
}

type attempt struct {
	ID       string `json:"id"`
	Category string `json:"category"`
	Pass     bool   `json:"pass"`
}

// attempts leaves out the unscored answers.
func attempts(v []Verdict, category func(id string) (string, bool)) ([]attempt, error) {
	out := []attempt{}
	for _, verdict := range v {
		if verdict.State == sandbox.Unscored {
			continue
		}
		c, ok := category(verdict.ID)
		if !ok {
			return nil, fmt.Errorf("question sans catégorie : %s", verdict.ID)
		}
		out = append(out, attempt{verdict.ID, c, verdict.State == sandbox.Passed})
	}
	return out, nil
}

// callStats is callKernel for the statistics: the scorers before may have filled the child, a second one is new.
func callStats(ctx context.Context, b *sandbox.Box, in, out any) error {
	err := callKernel(ctx, b, in, out, batchTimeout)
	if errors.Is(err, sandbox.ErrMemory) {
		err = callKernel(ctx, b, in, out, batchTimeout)
	}
	return err
}

// Interval gives the 95% interval of the score of v, where cats gives the category of each question. A question answered
// several times counts once, with its pass rate. Unscored answers are ignored, as if they had not been asked: the caller
// must show how many there are. Without any scored answer, the interval is 0 to 1.
func Interval(ctx context.Context, b *sandbox.Box, v []Verdict, cats map[string]string) (lo, hi float64, err error) {
	list, err := attempts(v, func(id string) (string, bool) { c, ok := cats[id]; return c, ok })
	if err != nil {
		return 0, 0, err
	}
	var bounds [2]float64
	if err := callStats(ctx, b, map[string]any{"attempts": list}, &bounds); err != nil {
		return 0, 0, err
	}
	return bounds[0], bounds[1], nil
}

// Pair is the difference a - b of two scores, with its 95% interval.
type Pair struct {
	Delta, Lo, Hi float64
	N             int  // questions scored on both sides
	Significant   bool // 0 is outside of the interval
}

// Paired compares two sets of answers question by question, and every question counts the same. The rules of Interval hold for
// the answers. Without any common question, N is 0 and nothing is significant.
func Paired(ctx context.Context, b *sandbox.Box, va, vb []Verdict) (Pair, error) {
	same := func(string) (string, bool) { return "all", true }
	a, _ := attempts(va, same) // no error without categories
	z, _ := attempts(vb, same)
	var reply *struct {
		Delta       float64    `json:"delta"`
		CI          [2]float64 `json:"ci"`
		N           int        `json:"n"`
		Significant bool       `json:"significant"`
	}
	if err := callStats(ctx, b, map[string]any{"a": a, "b": z}, &reply); err != nil || reply == nil {
		return Pair{}, err
	}
	return Pair{reply.Delta, reply.CI[0], reply.CI[1], reply.N, reply.Significant}, nil
}
