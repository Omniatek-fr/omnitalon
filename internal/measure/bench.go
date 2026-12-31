package measure

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/Omniatek-fr/omnitalon/internal/chat"
	"github.com/Omniatek-fr/omnitalon/internal/fault"
	"github.com/Omniatek-fr/omnitalon/internal/hardware"
	"github.com/Omniatek-fr/omnitalon/internal/sandbox"
	"github.com/Omniatek-fr/omnitalon/internal/scoring"
)

// Engine starts llama-server.
type Engine interface {
	// Start returns once the model answers. A *fault.Fault is the model's; any other error is ours. When ctx ends, it stops
	// what it started and returns.
	Start(ctx context.Context, c Config) (*Server, error)
}

// Server is a running engine with its model, as its log and its answers describe it once it is ready.
type Server struct {
	URL     string // "http://127.0.0.1:21200"
	Log     string // path
	Command []string
	Info    Info
	Placed  Placed
	Stop    func() error // returns once the process has ended
}

// Info is what the server says of the model. A value that cannot be read is -1.
type Info struct{ Ctx, CtxTrain, CardLayers, TotalLayers int }

// Placed says where the weights are.
type Placed struct {
	Known bool               // false: the log says nothing
	Cards map[string]float64 // MiB on each card
}

// Bank gives the questions.
type Bank interface {
	Question(id, lang string) (Asked, error)
}

// Asked is a question in one language, ready to be sent.
type Asked struct {
	Messages  []json.RawMessage // of the chat API
	Tools     []json.RawMessage // of the chat API; none: a question with a text answer
	Results   []chat.ToolResult
	MaxSteps  int // turns with tools; 0: 6
	MaxTokens int // of an answer without thinking; 0: the default of the family
	// Item gives what the scorers need. answer is the JSON of a text, or of a list of chat.Turn with tools.
	Item func(answer json.RawMessage) scoring.Item
}

// Deps is what the bench needs from the other packages.
type Deps struct {
	Engine     Engine
	Bank       Bank
	Box        *sandbox.Box                              // shared, the caller closes it
	RAMFreeMiB func() int                                // asked every second: it must be quick; -1 unknown
	Cards      func(ctx context.Context) []hardware.Card // read before and after a start
}

const (
	minRAMMiB  = 1024
	minCardMiB = 300 // a smaller rise of the memory of a card proves nothing
	minTPS     = 2.0
)

// Variables for the tests.
var (
	watchEvery = time.Second
	slowSpan   = 30 * time.Second
	stalled    = 30 * time.Minute // without any sign of the engine
	sleepGap   = 15 * time.Second // between two looks of the watch: beyond, the PC slept
)

// Llama is the Bench of the real models.
type Llama struct {
	deps  Deps
	score func(context.Context, []scoring.Item) ([]scoring.Verdict, error)
	meter *chat.Meter

	work sync.Mutex // held by the Load, Play or Close in progress
	// Below: under work.
	config Config
	server *Server
	client *chat.Client
	loaded Loaded
	ready  bool // the last Load succeeded: a server that is kept because it does not stop is not a loaded model

	mu     sync.Mutex
	cancel context.CancelCauseFunc // of the work in progress
}

var _ Bench = (*Llama)(nil)

func New(d Deps) *Llama {
	return &Llama{deps: d, meter: chat.NewMeter(), score: func(ctx context.Context, items []scoring.Item) ([]scoring.Verdict, error) {
		return scoring.Score(ctx, d.Box, items)
	}}
}

var (
	errClosed = errors.New("the bench was closed")
	errSlept  = errors.New("the PC slept") // not a fault: a fault of a Load is the model's
)

// begin waits for its turn. Close can end the context that it returns.
func (b *Llama) begin(ctx context.Context) (context.Context, func()) {
	b.work.Lock()
	ctx, cancel := context.WithCancelCause(ctx)
	b.mu.Lock()
	b.cancel = cancel
	b.mu.Unlock()
	return ctx, func() {
		cancel(nil)
		b.work.Unlock()
	}
}

// Close interrupts what is going on and stops the model. The bench can load another one afterwards.
func (b *Llama) Close() error {
	b.mu.Lock()
	if b.cancel != nil {
		b.cancel(errClosed)
	}
	b.mu.Unlock()
	b.work.Lock()
	defer b.work.Unlock()
	return b.unload()
}

// unload stops the model. One that does not stop is kept, to be stopped again: two models must never be measured together.
func (b *Llama) unload() error {
	b.meter.Phase("")
	b.ready = false
	if b.server == nil {
		return nil
	}
	if err := b.server.Stop(); err != nil {
		return fmt.Errorf("the engine does not stop: %w", err)
	}
	b.server, b.client, b.loaded = nil, nil, Loaded{}
	return nil
}

// unloadFor stops the model because of err.
func (b *Llama) unloadFor(err error) error {
	if stuck := b.unload(); stuck != nil {
		return errors.Join(err, stuck)
	}
	return err
}

func (b *Llama) Live() Live {
	now := b.meter.Now()
	return Live{Phase: now.Phase, TPS: now.TPS, Tokens: now.Tokens}
}

func (b *Llama) Load(ctx context.Context, c Config) (Loaded, error) {
	ctx, end := b.begin(ctx)
	defer end()
	if b.ready && digest(b.config) == digest(c) && b.client.Healthy(ctx) {
		return b.loaded, nil
	}
	if err := b.unload(); err != nil {
		return Loaded{}, err
	}
	free := b.deps.RAMFreeMiB()
	if free >= 0 && free < minRAMMiB { // the other programs took it: the model has done nothing
		return Loaded{}, fmt.Errorf("only %d MiB of memory are free before the start", free)
	}
	cards := b.deps.Cards(ctx)
	b.meter.Phase("load")
	defer b.meter.Phase("")
	begin := time.Now()
	err := b.watch(ctx, func(ctx context.Context) (err error) {
		b.server, err = b.deps.Engine.Start(ctx, c)
		return err
	})
	if err == nil {
		b.config, b.client = c, chat.New(b.server.URL, b.meter)
		b.loaded = b.describe(ctx, c, cards, free)
		b.loaded.LoadS = time.Since(begin).Seconds()
		err = b.refuse(c)
	}
	if ctx.Err() != nil { // whatever it looks like, the start was interrupted
		err = context.Cause(ctx)
	}
	if err != nil {
		return Loaded{}, b.unloadFor(err)
	}
	b.ready = true
	return b.loaded, nil
}

// describe compares the memory of the cards with the one before the start. ramBefore is the free memory of the PC then.
func (b *Llama) describe(ctx context.Context, c Config, before []hardware.Card, ramBefore int) Loaded {
	s := b.server
	l := Loaded{Ctx: s.Info.Ctx, CtxTrain: s.Info.CtxTrain, CardLayers: s.Info.CardLayers, TotalLayers: s.Info.TotalLayers,
		CardMiB: map[string]float64{}, CardUsedMiB: -1, CardFreeMiB: -1, RAMFreeMiB: b.deps.RAMFreeMiB(), Command: s.Command}
	placed := 0.0
	for name, mib := range s.Placed.Cards {
		l.CardMiB[name] = mib
		placed += mib
	}
	if c.Variant == "cpu" {
		return l
	}
	free := map[string]int{}
	for _, card := range before {
		free[card.ID] = card.FreeMiB
	}
	for _, card := range b.deps.Cards(ctx) {
		was, seen := free[card.ID]
		if card.Kind == hardware.Unified { // its free memory is that of the PC, cut to a limit that would hide a part of the model
			was, card.FreeMiB = ramBefore, l.RAMFreeMiB
		}
		if !seen || was < 0 || card.FreeMiB < 0 {
			continue
		}
		used := max(was-card.FreeMiB, 0)
		if card.Kind == hardware.Unified { // macOS may count the weights as a copy of their file, that it can drop: they are used all the same
			used = max(used, int(placed))
		}
		l.CardUsedMiB = max(l.CardUsedMiB, 0) + used
		if used >= minCardMiB && (l.CardFreeMiB < 0 || card.FreeMiB < l.CardFreeMiB) {
			l.CardFreeMiB = card.FreeMiB
		}
	}
	// The log knows best. Without it, the layers, then the memory of the cards.
	switch {
	case s.Placed.Known:
		l.OnCard = len(s.Placed.Cards) > 0
	case s.Info.CardLayers >= 0:
		l.OnCard = s.Info.CardLayers > 0
	default:
		l.OnCard = l.CardUsedMiB >= minCardMiB
	}
	return l
}

// refuse gives the fault of a model that started in a way that must not be measured.
func (b *Llama) refuse(c Config) error {
	l := b.loaded
	switch {
	case l.RAMFreeMiB >= 0 && l.RAMFreeMiB < minRAMMiB:
		return fault.New("model.ram", nil, "free_mib", l.RAMFreeMiB)
	case l.Ctx > 0 && l.Ctx < c.Ctx:
		return fault.New("model.ctx", nil, "asked", c.Ctx, "given", l.Ctx)
	case c.Variant != "cpu" && !l.OnCard:
		return fault.New("engine.offcard", nil, "variant", c.Variant)
	}
	return nil
}

// watch runs f and interrupts it when the memory of the PC runs out, when the model writes too slowly, when the engine is
// stuck or when the PC has slept. Its error is then the reason: a fault for the model, or an error of ours.
func (b *Llama) watch(ctx context.Context, f func(context.Context) error) error {
	ctx, stop := context.WithCancelCause(ctx)
	last, asleep := time.Now(), false // used by the watch, then by this function once the watch has ended
	slept := func() bool {
		was := last
		last = time.Now()
		asleep = asleep || last.Round(0).Sub(was.Round(0)) > sleepGap // the clock on the wall: the other one may stop with the PC
		return asleep
	}
	var ended sync.WaitGroup
	ended.Go(func() {
		tick := time.NewTicker(watchEvery)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
			if slept() {
				stop(errSlept)
				return
			}
			if free := b.deps.RAMFreeMiB(); free >= 0 && free < minRAMMiB {
				stop(fault.New("model.ram", nil, "free_mib", free))
			} else if tps, slow := b.meter.Slow(minTPS, slowSpan); slow {
				stop(fault.New("model.slow", nil, "tps", tps))
			} else if b.meter.Now().Phase != "load" && b.meter.Idle() > stalled+silence(b.meter.Unseen()) { // a start has its own limit
				stop(errors.New("the engine gives no sign any more"))
			}
		}
	})
	err := f(ctx)
	why := context.Cause(ctx)
	stop(nil)
	ended.Wait()
	if why == nil && slept() { // f ended before the watch looked: what it says comes from a PC that slept
		why = errSlept
	}
	if why != nil {
		return why
	}
	return err
}

// silence is how long a model that is not too slow may take to write tokens that come in one piece.
func silence(tokens int) time.Duration {
	return time.Duration(float64(tokens) / minTPS * float64(time.Second))
}

func (b *Llama) Play(ctx context.Context, s Step) (Reading, error) {
	ctx, end := b.begin(ctx)
	defer end()
	if !b.ready {
		return Reading{}, errors.New("no model is loaded")
	}
	b.meter.Phase("") // a step is not cut for the slowness of the one before
	begin := time.Now()
	for try := 1; ; try++ {
		var r Reading
		var judge judge
		err := b.watch(ctx, func(ctx context.Context) (err error) {
			r, judge, err = b.run(ctx, s)
			return err
		})
		if ctx.Err() != nil {
			return Reading{}, context.Cause(ctx)
		}
		if err == nil && judge != nil { // outside the watch: the memory that the scorers use is not the model's
			err = judge(ctx, &r)
			if ctx.Err() != nil {
				err = context.Cause(ctx)
			}
			return r, err
		}
		if err == nil {
			return r, nil
		}
		r = unread()
		r.WallS = time.Since(begin).Seconds()
		f, _ := errors.AsType[*fault.Fault](err)
		switch {
		case f != nil && f.Code == "model.slow":
			r.Fault = f
			return r, nil
		case f != nil && f.Code == "model.ram":
			r.Fault = f
			return r, b.unload()
		case f != nil:
			return Reading{}, err
		case !b.client.Healthy(ctx):
			return Reading{}, b.unloadFor(fault.New("engine.dies", err))
		case try == 1: // the engine answers: it is asked once more, after a sleep of the PC too
		case errors.Is(err, chat.ErrOutput) && (s.Kind == Question || s.Kind == Needles):
			r.fail("the engine cannot read the answer of the model")
			return r, nil
		case errors.Is(err, chat.ErrOutput):
			r.Fault = fault.New("engine.gibberish", err)
			return r, nil
		default:
			return Reading{}, err
		}
	}
}

// unread is a reading that holds nothing yet.
func unread() Reading {
	return Reading{TTFTS: -1, ReadTPS: -1, WriteTPS: -1, ReadTokens: -1, WriteTokens: -1, ThinkTokens: -1}
}

func readingOf(r chat.Reply) Reading {
	return Reading{WallS: r.WallS, TTFTS: r.FirstS, ReadTPS: r.ReadTPS(), WriteTPS: r.WriteTPS(), ReadTokens: r.PromptTokens,
		WriteTokens: r.WriteTokens, ThinkTokens: r.ThinkTokens, Cut: r.Cut}
}

func (r *Reading) fail(detail string) {
	none := 0.0
	r.State, r.Partial, r.Detail = sandbox.Failed, &none, detail
}

func shorten(s string, n int) string {
	if r := []rune(strings.TrimSpace(s)); len(r) > n {
		return string(r[:n])
	}
	return strings.TrimSpace(s)
}
