package measure

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Omniatek-fr/omnitalon/internal/chat"
	"github.com/Omniatek-fr/omnitalon/internal/choice"
	"github.com/Omniatek-fr/omnitalon/internal/fault"
	"github.com/Omniatek-fr/omnitalon/internal/guard"
	"github.com/Omniatek-fr/omnitalon/internal/hardware"
	"github.com/Omniatek-fr/omnitalon/internal/sandbox"
	"github.com/Omniatek-fr/omnitalon/internal/scoring"
)

func TestMain(m *testing.M) {
	if len(os.Args) == 2 && os.Args[1] == guard.Command {
		os.Exit(guard.Main())
	}
	if len(os.Args) == 2 && os.Args[1] == "sandbox-child" {
		os.Exit(sandbox.ChildMain(os.Stdin, os.Stdout))
	}
	watchEvery = 10 * time.Millisecond
	os.Exit(m.Run())
}

// said is what the fake model answers.
type said struct {
	text, thinking string
	call           string // name of the tool called
	cut            bool
	status         int           // 0: 200
	pause          time.Duration // between two words
}

type request struct {
	Messages    []struct{ Role, Content string }
	MaxTokens   int             `json:"max_tokens"`
	Temperature *float64        `json:"temperature"`
	Seed        *int            `json:"seed"`
	CachePrompt *bool           `json:"cache_prompt"`
	Tools       json.RawMessage `json:"tools"`
	Stream      bool            `json:"stream"`
	Template    struct {
		Think *bool `json:"enable_thinking"`
	} `json:"chat_template_kwargs"`
}

func (r request) text() string { return r.Messages[0].Content }

// fake is an engine, its server and the PC around them.
type fake struct {
	t       *testing.T
	answer  func(r request) said
	asked   []request
	starts  int
	stops   int
	stuck   error // of the next stops
	startFn func(ctx context.Context) error
	server  Server // Info and Placed of the next start
	dead    atomic.Bool
	ram     atomic.Int64
	cards   []int // free memory of the card, reading after reading
}

// words2 counts two tokens in a word.
func words2(text string) int { return 2 * len(strings.Fields(text)) }

func (f *fake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if f.dead.Load() {
		panic(http.ErrAbortHandler)
	}
	switch r.URL.Path {
	case "/tokenize":
		var body struct{ Content string }
		json.NewDecoder(r.Body).Decode(&body)
		json.NewEncoder(w).Encode(map[string]any{"tokens": make([]int, words2(body.Content))})
	case "/v1/chat/completions":
		var req request
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			f.t.Error(err)
		}
		f.asked = append(f.asked, req)
		a := f.answer(req)
		if a.status != 0 {
			w.WriteHeader(a.status)
			fmt.Fprint(w, a.text)
			return
		}
		if req.Stream {
			f.stream(w, r, req, a)
		} else {
			f.block(w, r, req, a)
		}
	}
}

// block gives the answer in one piece, after a.pause.
func (f *fake) block(w http.ResponseWriter, r *http.Request, req request, a said) {
	select {
	case <-time.After(a.pause):
	case <-r.Context().Done():
		return
	}
	message := map[string]any{"content": a.text, "reasoning_content": a.thinking}
	if a.call != "" {
		message["tool_calls"] = []any{map[string]any{"id": "1", "function": map[string]any{"name": a.call, "arguments": "{}"}}}
	}
	json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": message, "finish_reason": "stop"}},
		"usage": map[string]any{"prompt_tokens": words2(req.text()), "completion_tokens": 10}})
}

func (f *fake) stream(w http.ResponseWriter, r *http.Request, req request, a said) {
	send := func(v any) {
		data, _ := json.Marshal(v)
		fmt.Fprintf(w, "data: %s\n\n", data)
		w.(http.Flusher).Flush()
	}
	n := 0
	for i, text := range []string{a.thinking, a.text} {
		for _, word := range strings.SplitAfter(text, " ") {
			if word == "" {
				continue
			}
			n++
			field := []string{"reasoning_content", "content"}[i]
			send(map[string]any{"choices": []any{map[string]any{"delta": map[string]any{field: word}}}, "timings": map[string]any{"predicted_n": n}})
			select {
			case <-time.After(a.pause):
			case <-r.Context().Done():
				return
			}
		}
	}
	reason := "stop"
	if a.cut {
		reason = "length"
	}
	send(map[string]any{"choices": []any{map[string]any{"delta": map[string]any{}, "finish_reason": reason}}})
	send(map[string]any{"choices": []any{}, "usage": map[string]any{"prompt_tokens": words2(req.text()), "completion_tokens": n}, "timings": map[string]any{"cache_n": 0}})
}

func (f *fake) Start(ctx context.Context, c Config) (*Server, error) {
	f.starts++
	if f.startFn != nil {
		if err := f.startFn(ctx); err != nil {
			return nil, err
		}
	}
	f.dead.Store(false)
	h := httptest.NewServer(f)
	s := f.server
	s.URL, s.Command = h.URL, []string{"llama-server"}
	s.Stop = func() error {
		if f.stuck != nil {
			return f.stuck
		}
		f.stops++
		h.CloseClientConnections()
		h.Close()
		return nil
	}
	return &s, nil
}

func newBench(t *testing.T) (*Llama, *fake) {
	f := &fake{t: t, answer: func(request) said { return said{text: "**Orange**."} }}
	f.server = Server{Info: Info{Ctx: 8192, CtxTrain: 40960, CardLayers: 33, TotalLayers: 33}, Placed: Placed{Known: true, Cards: map[string]float64{"CUDA0": 2400}}}
	f.ram.Store(16000)
	b := New(Deps{Engine: f, RAMFreeMiB: func() int { return int(f.ram.Load()) }, Cards: func(context.Context) []hardware.Card {
		free := -1
		if len(f.cards) > 0 {
			free, f.cards = f.cards[0], f.cards[1:]
		}
		return []hardware.Card{{ID: "a", Kind: hardware.Dedicated, FreeMiB: free}}
	}})
	b.score = func(context.Context, []scoring.Item) ([]scoring.Verdict, error) {
		t.Error("nothing to score")
		return nil, errors.New("not expected")
	}
	t.Cleanup(func() { b.Close() })
	return b, f
}

var onCard = Config{ModelID: "m", Files: []string{"/x/m.gguf"}, Variant: "cuda13", Ctx: 8192,
	Sampling: map[string]any{"temp": 0.7, "top_k": 20.0}}

func loaded(t *testing.T) (*Llama, *fake) {
	b, f := newBench(t)
	if _, err := b.Load(t.Context(), onCard); err != nil {
		t.Fatal(err)
	}
	return b, f
}

func play(t *testing.T, b *Llama, s Step) Reading {
	t.Helper()
	r, err := b.Play(t.Context(), s)
	if err != nil {
		t.Fatalf("%+v: %v", s, err)
	}
	return r
}

func TestLoad(t *testing.T) {
	b, f := newBench(t)
	f.cards = []int{8000, 5400}
	l, err := b.Load(t.Context(), onCard)
	if err != nil || !l.OnCard || l.CardUsedMiB != 2600 || l.CardFreeMiB != 5400 || l.CardLayers != 33 || l.RAMFreeMiB != 16000 {
		t.Fatalf("%+v, %v", l, err)
	}
	b.Load(t.Context(), onCard)
	if f.starts != 1 {
		t.Error("the model already loaded was started again")
	}
	other := onCard
	other.Args = []string{"-ub", "1024"}
	b.Load(t.Context(), other)
	if f.starts != 2 || f.stops != 1 {
		t.Errorf("%d starts, %d stops: another setting asks for a new start", f.starts, f.stops)
	}
}

// On a Mac the memory of the card is that of the PC: the limit of the card hides nothing, and weights that macOS counts as a
// copy of their file are used all the same.
func TestLoadOnAMac(t *testing.T) {
	for _, c := range []struct{ after, used int }{{12000, 4000}, {15500, 2400}} {
		b, f := newBench(t)
		b.deps.Cards = func(context.Context) []hardware.Card {
			return []hardware.Card{{ID: "apple", Kind: hardware.Unified, TotalMiB: 10922, FreeMiB: 10922}}
		}
		f.startFn = func(context.Context) error { f.ram.Store(int64(c.after)); return nil }
		if l, err := b.Load(t.Context(), onCard); err != nil || l.CardUsedMiB != c.used || l.CardFreeMiB != c.after {
			t.Errorf("%d MiB free after the start: %+v, %v", c.after, l, err)
		}
	}
}

func TestLoadRefusals(t *testing.T) {
	for name, tc := range map[string]struct {
		change func(f *fake)
		code   string // "": the error is ours
	}{
		"processor instead of the card": {func(f *fake) { f.server.Placed.Cards = nil }, "engine.offcard"},
		"silent log, no layer":          {func(f *fake) { f.server.Placed.Known, f.server.Info.CardLayers = false, 0 }, "engine.offcard"},
		"silent log, card not filled": {func(f *fake) {
			f.server.Placed.Known, f.server.Info.CardLayers, f.cards = false, -1, []int{8000, 7900}
		}, "engine.offcard"},
		"smaller context":    {func(f *fake) { f.server.Info.Ctx = 4096 }, "model.ctx"},
		"fault of the start": {func(f *fake) { f.startFn = func(context.Context) error { return fault.New("engine.start", nil) } }, "engine.start"},
		"memory runs out": {func(f *fake) {
			f.startFn = func(ctx context.Context) error { f.ram.Store(900); <-ctx.Done(); return ctx.Err() }
		}, "model.ram"},
		"no memory to begin with": {func(f *fake) { f.ram.Store(900) }, ""},
	} {
		b, f := newBench(t)
		tc.change(f)
		_, err := b.Load(t.Context(), onCard)
		got, _ := errors.AsType[*fault.Fault](err)
		if err == nil || (got == nil) != (tc.code == "") || got != nil && got.Code != tc.code {
			t.Errorf("%s: %v", name, err)
		}
		if b.server != nil {
			t.Errorf("%s: the engine still runs", name)
		}
	}
}

// A PC that sleeps never counts against the model.
func TestSleep(t *testing.T) {
	old := sleepGap
	defer func() { sleepGap = old }()
	b, f := newBench(t)
	for name, start := range map[string]func(context.Context) error{
		"seen by the watch":     func(ctx context.Context) error { <-ctx.Done(); return fault.New("engine.start", ctx.Err()) },
		"start ended before it": func(context.Context) error { time.Sleep(3 * time.Millisecond); return fault.New("engine.start", nil) },
	} {
		sleepGap, f.startFn = time.Millisecond, start // each look of the watch finds a hole
		_, err := b.Load(t.Context(), onCard)
		if _, model := errors.AsType[*fault.Fault](err); model || !errors.Is(err, errSlept) {
			t.Errorf("%s: %v", name, err)
		}
	}

	sleepGap, f.startFn = old, nil
	if _, err := b.Load(t.Context(), onCard); err != nil {
		t.Fatal(err)
	}
	f.answer = func(request) said { // the PC sleeps during the first answer
		if len(f.asked) == 1 {
			return said{text: "a b", pause: 5 * time.Second}
		}
		return said{text: "a b"}
	}
	sleepGap = 500 * time.Millisecond
	watchEvery = 600 * time.Millisecond
	defer func() { watchEvery = 10 * time.Millisecond }()
	if r := play(t, b, Step{Kind: Write, Pass: 1}); r.Fault != nil || r.WallS > 0.5 || len(f.asked) != 2 {
		t.Errorf("%d questions, %+v", len(f.asked), r)
	}
}

// An engine that does not stop is not a loaded model.
func TestStopFails(t *testing.T) {
	b, f := newBench(t)
	f.stuck = errors.New("stuck")
	f.server.Placed.Cards = nil
	for range 2 {
		if l, err := b.Load(t.Context(), onCard); err == nil {
			t.Fatalf("a refused model is loaded: %+v", l)
		}
	}
	if _, err := b.Play(t.Context(), Step{Kind: Warmup}); err == nil {
		t.Error("a refused model was measured")
	}

	f.stuck, f.server.Placed.Cards = nil, map[string]float64{"CUDA0": 2400}
	if _, err := b.Load(t.Context(), onCard); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	f.startFn = func(context.Context) error { cancel(); f.stuck = errors.New("stuck"); return nil }
	other := onCard
	other.Ctx = 4096
	b.Load(ctx, other)
	if _, err := b.Load(t.Context(), onCard); err == nil {
		t.Error("two models at the same time")
	}
	f.stuck, f.startFn = nil, nil
}

func TestWriteSpeed(t *testing.T) {
	b, f := loaded(t)
	f.answer = func(request) said {
		return said{thinking: "hm hm ", text: strings.Repeat("word ", 18), pause: 10 * time.Millisecond, cut: true}
	}
	texts := map[string]bool{}
	for _, item := range []string{"", Code} {
		for pass := 1; pass <= 3; pass++ {
			r := play(t, b, Step{Kind: Write, Item: item, Pass: pass, Lang: "fr"})
			if r.WriteTPS < 40 || r.WriteTPS > 100 || r.TTFTS < 0 || r.TTFTS > 0.1 || r.WriteTokens != 20 || r.ThinkTokens == 0 {
				t.Errorf("%+v", r)
			}
			last := f.asked[len(f.asked)-1]
			texts[last.text()] = true
			if last.MaxTokens != 256 || *last.Temperature != 0 || *last.CachePrompt || *last.Template.Think {
				t.Errorf("request: %+v", last)
			}
		}
	}
	if len(texts) != 6 {
		t.Errorf("%d different texts out of 6", len(texts))
	}
	f.answer = func(request) said { return said{} }
	if r := play(t, b, Step{Kind: Write, Pass: 1}); r.Fault == nil || r.WriteTPS != -1 {
		t.Errorf("a model that writes nothing: %+v", r)
	}
}

func TestReadIsNeverCached(t *testing.T) {
	b, f := loaded(t)
	begins := map[string]bool{}
	for _, target := range []int{500, 4000} {
		for pass := 1; pass <= 3; pass++ {
			r := play(t, b, Step{Kind: Read, Item: fmt.Sprint(target), Pass: pass})
			if r.ReadTokens > target || r.ReadTokens*100 < target*97 || r.ReadTPS <= 0 {
				t.Errorf("%d tokens: %+v", target, r)
			}
			last := f.asked[len(f.asked)-1]
			if *last.CachePrompt {
				t.Error("the text may come from the cache")
			}
			begins[last.text()[:20]] = true
		}
	}
	if len(begins) != 6 {
		t.Error("two texts begin the same way")
	}
	if _, err := b.Play(t.Context(), Step{Kind: Read, Item: "8100", Pass: 1}); err == nil {
		t.Error("a text longer than the context was sent")
	}
}

func TestCheckCatchesGibberish(t *testing.T) {
	b, f := loaded(t)
	if r := play(t, b, Step{Kind: Check, Lang: "fr"}); r.State != sandbox.Passed || r.Fault != nil {
		t.Errorf("right answer: %+v", r)
	}
	for _, text := range []string{"", "@@@@@@", "oran oran ge"} {
		f.answer = func(request) said { return said{text: text} }
		if r := play(t, b, Step{Kind: Check}); r.State != sandbox.Failed || r.Fault == nil || r.Fault.Code != "engine.gibberish" {
			t.Errorf("%q: %+v", text, r)
		}
	}
	f.answer = func(request) said { return said{text: strings.Repeat("orange ", 64), cut: true} }
	if r := play(t, b, Step{Kind: Check}); r.State != sandbox.Failed || r.Fault == nil {
		t.Errorf("a word without end: %+v", r)
	}
}

func TestNeedles(t *testing.T) {
	b, f := loaded(t)
	step := Step{Kind: Needles, Item: "8192", Pass: 1, Lang: "fr"}
	codes := hiddenCodes(step, 8192)
	for _, tc := range []struct {
		text  string
		cut   bool
		state sandbox.State
	}{
		{strings.Join(codes, "\n"), false, sandbox.Passed},
		{"1: " + codes[0][:2] + " " + codes[0][2:] + ", " + strings.Join(codes[2:], ", "), false, sandbox.Passed},
		{strings.Join(codes[:3], "\n"), false, sandbox.Failed},
		{strings.Join(codes[:3], "\n"), true, sandbox.Unscored},
		{strings.Repeat("blah ", 300), true, sandbox.Failed},
	} {
		f.answer = func(request) said { return said{text: tc.text, cut: tc.cut} }
		if r := play(t, b, step); r.State != tc.state || r.ReadTokens > 8192*93/100 || r.ReadTokens < 8192*90/100 {
			t.Errorf("%q: %+v", tc.text, r)
		}
	}
	text := f.asked[0].text()
	for i, code := range codes {
		if at := strings.Index(text, code) * 100 / len(text); at < depths[i]-3 || at > depths[i]+3 {
			t.Errorf("code %d at %d %%", i+1, at)
		}
	}
	if text != f.asked[1].text() {
		t.Error("the text changes from one model to the next")
	}
}

type oneQuestion Asked

func (q oneQuestion) Question(id, lang string) (Asked, error) {
	if id != "q" || lang != "fr" {
		return Asked{}, errors.New("no such question")
	}
	return Asked(q), nil
}

var theQuestion = Step{Kind: Question, Item: "q", Pass: 2, Lang: "fr"}

func withQuestion(t *testing.T) (*Llama, *fake, *[]string) {
	b, f := loaded(t)
	b.deps.Bank = oneQuestion{Messages: user("combien ?"), Item: func(answer json.RawMessage) scoring.Item {
		return scoring.Item{ID: "q", Category: "reasoning", Answer: answer}
	}}
	scored := &[]string{}
	b.score = func(_ context.Context, items []scoring.Item) ([]scoring.Verdict, error) {
		*scored = append(*scored, string(items[0].Answer))
		half := 0.5
		return []scoring.Verdict{{State: sandbox.TimedOut, Partial: &half, Detail: "late"}}, nil
	}
	return b, f, scored
}

func TestQuestion(t *testing.T) {
	b, f, scored := withQuestion(t)
	f.answer = func(request) said { return said{text: "<think>one, two</think>ANSWER: 2"} }
	r := play(t, b, theQuestion)
	if r.State != sandbox.TimedOut || *r.Partial != 0.5 || r.Detail != "late" || !slices.Equal(*scored, []string{`"ANSWER: 2"`}) || r.ThinkTokens == 0 {
		t.Errorf("%+v, scored %q", r, *scored)
	}
	if q := f.asked[0]; *q.Seed != 2 || *q.Temperature != 0.7 || q.MaxTokens != 2048 || *q.Template.Think {
		t.Errorf("request: %+v", q)
	}

	f.answer = func(request) said { return said{thinking: "one, two", cut: false} }
	if r := play(t, b, theQuestion); r.State != sandbox.Failed || len(*scored) != 1 {
		t.Errorf("empty answer: %+v", r)
	}

	// A model that thinks although asked not to has the room to finish.
	f.asked = nil
	f.answer = func(q request) said {
		if q.MaxTokens < 4000 {
			return said{thinking: "one, two", cut: true}
		}
		return said{thinking: "one, two, three", text: "ANSWER: 3"}
	}
	if r := play(t, b, theQuestion); r.Cut || r.State != sandbox.TimedOut || len(f.asked) != 2 || f.asked[1].MaxTokens > 8192-256 {
		t.Errorf("%+v after %+v", r, f.asked)
	}

	f.answer = func(request) said { return said{text: "and so on", cut: true} }
	if r := play(t, b, theQuestion); !r.Cut {
		t.Error("the cut is not recorded")
	}

	b.deps.Bank = oneQuestion{Messages: user(strings.Repeat("long ", 5000))}
	if r := play(t, b, theQuestion); r.State != sandbox.Unscored {
		t.Errorf("a question longer than the context: %+v", r)
	}
}

func TestThinkingAndLimits(t *testing.T) {
	b, f, _ := withQuestion(t)
	f.answer = func(request) said { return said{text: "2"} }
	category := ""
	q := Asked{Messages: user("combien ?"), Item: func(json.RawMessage) scoring.Item { return scoring.Item{Category: category} }}
	for _, tc := range []struct {
		think     bool
		ctx       int
		category  string
		own, want int
	}{
		{false, 32768, "writing", 0, 1024},
		{false, 32768, "code", 0, 2048},
		{false, 32768, "reasoning", 0, 2048},
		{false, 32768, "code", 300, 300},
		{true, 32768, "writing", 0, 8192},
		{true, 4096, "writing", 0, 4096 - 256 - 4}, // the question holds 4 tokens
	} {
		c := onCard
		c.Think, c.Ctx, f.server.Info.Ctx = tc.think, tc.ctx, tc.ctx
		if _, err := b.Load(t.Context(), c); err != nil {
			t.Fatal(err)
		}
		category, q.MaxTokens = tc.category, tc.own
		b.deps.Bank = oneQuestion(q)
		play(t, b, theQuestion)
		if last := f.asked[len(f.asked)-1]; *last.Template.Think != tc.think || last.MaxTokens != tc.want {
			t.Errorf("%+v: thinking %v, %d tokens", tc, *last.Template.Think, last.MaxTokens)
		}
	}
}

func TestToolQuestion(t *testing.T) {
	old := stalled
	stalled = 50 * time.Millisecond
	defer func() { stalled = old }()
	b, f, scored := withQuestion(t)
	q := Asked(b.deps.Bank.(oneQuestion))
	q.Tools = []json.RawMessage{json.RawMessage(`{"type":"function","function":{"name":"clock"}}`)}
	q.Results = []chat.ToolResult{{Name: "clock", Result: strings.Repeat("noon ", 2600)}}
	b.deps.Bank = oneQuestion(q)
	f.answer = func(r request) said { // each turn is silent for longer than an engine that shows its words may be
		if len(r.Messages) == 1 {
			return said{call: "clock", pause: 150 * time.Millisecond}
		}
		return said{text: "It is " + r.Messages[2].Content[:4], pause: 150 * time.Millisecond}
	}
	play(t, b, theQuestion)
	want := `[{"tool_calls":[{"name":"clock","args":{}}],"content":""},{"tool_calls":[],"content":"It is noon"}]`
	if !slices.Equal(*scored, []string{want}) {
		t.Errorf("scored %q", *scored)
	}
	if len(f.asked) != 2 || f.asked[0].Stream || f.asked[0].Tools == nil || f.asked[1].MaxTokens >= f.asked[0].MaxTokens {
		t.Errorf("requests: %+v", f.asked)
	}

	// A silence has a limit all the same: one token at 2 per second, twice.
	q.MaxTokens = 1
	b.deps.Bank = oneQuestion(q)
	f.answer = func(request) said { return said{pause: time.Minute} }
	begin := time.Now()
	if _, err := b.Play(t.Context(), theQuestion); err == nil || time.Since(begin) > 10*time.Second {
		t.Errorf("a stuck engine: %v after %v", err, time.Since(begin))
	}
	q.Tools = nil
	b.deps.Bank = oneQuestion(q)
	f.answer = func(request) said { return said{text: "a b", pause: time.Minute} }
	begin = time.Now()
	if _, err := b.Play(t.Context(), theQuestion); err == nil || time.Since(begin) > 10*time.Second {
		t.Errorf("a stuck engine that shows its words: %v after %v", err, time.Since(begin))
	}
}

func TestEngineErrors(t *testing.T) {
	b, f, _ := withQuestion(t)
	bad := 1
	f.answer = func(request) said {
		if bad--; bad >= 0 {
			return said{status: 500, text: "slot busy"}
		}
		return said{text: "2"}
	}
	if r := play(t, b, theQuestion); r.State != sandbox.TimedOut {
		t.Errorf("not played again: %+v", r)
	}
	bad = 2
	if _, err := b.Play(t.Context(), theQuestion); err == nil {
		t.Error("two errors gave a reading")
	}
	f.answer = func(request) said {
		return said{status: 500, text: "The model produced output that does not match the expected x format"}
	}
	if r := play(t, b, theQuestion); r.State != sandbox.Failed {
		t.Errorf("unreadable output of the model: %+v", r)
	}

	f.dead.Store(true)
	if _, err := b.Play(t.Context(), theQuestion); fault.Of(err).Code != "engine.dies" {
		t.Errorf("dead engine: %v", err)
	}
	if _, err := b.Load(t.Context(), onCard); err != nil || f.starts != 2 {
		t.Errorf("a dead engine is not started again: %v", err)
	}
}

func TestWatch(t *testing.T) {
	old := slowSpan
	slowSpan = 200 * time.Millisecond
	defer func() { slowSpan = old }()
	b, f := loaded(t)
	f.answer = func(request) said { return said{text: "a b c d", pause: 5 * time.Second} }
	if r := play(t, b, Step{Kind: Write, Pass: 1}); r.Fault == nil || r.Fault.Code != "model.slow" || b.server == nil {
		t.Errorf("slow model: %+v", r)
	}

	f.answer = func(request) said { return said{text: "a b c", pause: 30 * time.Millisecond} }
	if r := play(t, b, Step{Kind: Write, Pass: 2}); r.Fault != nil {
		t.Errorf("cut for the slowness of the step before: %+v", r)
	}

	f.answer = func(request) said { return said{text: "a b c d", pause: 5 * time.Second} }
	slowSpan = time.Hour
	go func() { time.Sleep(50 * time.Millisecond); f.ram.Store(1000) }()
	if r := play(t, b, Step{Kind: Write, Pass: 1}); r.Fault == nil || r.Fault.Code != "model.ram" || b.server != nil {
		t.Errorf("no memory left: %+v", r)
	}
	f.ram.Store(9000)

	if _, err := b.Load(t.Context(), onCard); err != nil {
		t.Fatal(err)
	}
	f.answer = func(request) said { return said{text: strings.Repeat("w ", 1000), pause: 5 * time.Millisecond} }
	stopped := make(chan error, 1)
	go func() {
		_, err := b.Play(t.Context(), Step{Kind: Write, Pass: 1})
		stopped <- err
	}()
	time.Sleep(700 * time.Millisecond)
	if l := b.Live(); l.Phase != "write" || l.TPS < 20 || l.TPS > 250 || l.Tokens < 10 {
		t.Errorf("live: %+v", l)
	}
	begin := time.Now()
	if err := b.Close(); err != nil || time.Since(begin) > time.Second {
		t.Errorf("Close: %v after %v", err, time.Since(begin))
	}
	if err := <-stopped; err == nil {
		t.Error("an interrupted step gave a reading")
	}
	if l := b.Live(); l.Phase != "" {
		t.Errorf("live after the end: %+v", l)
	}
}

func TestExchangeSeconds(t *testing.T) {
	if s := Seconds(Exchanges[Chat], 100, 25, 0); math.Abs(s-17) > 1e-9 {
		t.Errorf("%v s", s)
	}
	if s := Seconds(choice.Exchange{Read: 500, Write: 300}, 100, 25, 100); math.Abs(s-21) > 1e-9 {
		t.Errorf("%v s with thinking", s)
	}
	if Seconds(Exchanges[Chat], -1, 25, 0) != -1 {
		t.Error("an unknown speed gave a time")
	}
}

func TestKeyIgnoresPaths(t *testing.T) {
	c := onCard
	c.Files, c.Args, c.Settings = []string{"/y/m.gguf"}, []string{}, []string{}
	if c.Key() != onCard.Key() || len(c.Files) != 1 {
		t.Error("the key depends on the folder, or on an empty list")
	}
	c.Ctx = 4096
	if c.Key() == onCard.Key() {
		t.Error("the context is not in the key")
	}
}

// TestScoredForReal gives what the bench produces to the real scorers.
func TestScoredForReal(t *testing.T) {
	box := sandbox.Open(sandbox.Config{CacheDir: t.TempDir()})
	defer box.Close()
	for check, answer := range map[string]any{
		`{"type":"number","answer":2}`: "ANSWER: 2",
		`{"type":"tools","calls":[{"name":"weather","args":{"city":"Metz"}}],"final_regex":["rain"]}`: []chat.Turn{
			{ToolCalls: []chat.Call{{Name: "weather", Args: map[string]any{"city": "metz"}}}}, {ToolCalls: []chat.Call{}, Content: "Rain."}},
	} {
		data, _ := json.Marshal(answer)
		v, err := scoring.Score(t.Context(), box, []scoring.Item{{ID: "q", Task: json.RawMessage(`{"id":"q","prompt":"","check":` + check + `}`), Answer: data}})
		if err != nil || v[0].State != sandbox.Passed {
			t.Errorf("%s: %+v, %v", check, v, err)
		}
	}
}
