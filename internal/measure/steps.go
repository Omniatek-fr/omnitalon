package measure

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"strconv"
	"strings"

	"github.com/Omniatek-fr/omnitalon/internal/chat"
	"github.com/Omniatek-fr/omnitalon/internal/fault"
	"github.com/Omniatek-fr/omnitalon/internal/sandbox"
	"github.com/Omniatek-fr/omnitalon/internal/scoring"
)

const (
	warmupTokens = 8
	writeTokens  = 256
	readTokens   = 64
	checkTokens  = 64

	answerTokens  = 1024 // of a question
	longTokens    = 2048 // of code, of a reasoning, and of the hidden codes
	thinkTokens   = 8192 // of any answer with its thinking
	minAnswer     = 64
	templateRoom  = 256 // what the chat template adds to a question
	needlesFill   = 93  // % of the window
	needlesToFind = 4   // out of 5
	needlesAnswer = 128 // tokens: enough to write the five codes, with a few words around
)

// judge completes a reading once the model has nothing left to do.
type judge func(context.Context, *Reading) error

func (b *Llama) run(ctx context.Context, s Step) (Reading, judge, error) {
	switch s.Kind {
	case Warmup:
		r, err := b.client.Ask(ctx, chat.Request{Messages: user("Hello."), MaxTokens: warmupTokens, Options: b.greedy()})
		return readingOf(r), nil, err
	case Check:
		r, err := b.check(ctx, s)
		return r, nil, err
	case Write:
		r, err := b.speed(ctx, writeText(s), writeTokens)
		return r, nil, err
	case Read:
		r, err := b.read(ctx, s)
		return r, nil, err
	case Needles:
		r, err := b.needles(ctx, s)
		return r, nil, err
	case Question:
		return b.question(ctx, s)
	}
	return Reading{}, nil, fmt.Errorf("unknown kind of step: %q", s.Kind)
}

func user(text string) []json.RawMessage {
	data, _ := json.Marshal(map[string]string{"role": "user", "content": text})
	return []json.RawMessage{data}
}

// greedy are the options of a speed or of a check: the most likely word each time, and a text always read in full.
func (b *Llama) greedy() map[string]any {
	return map[string]any{"temperature": 0, "cache_prompt": false, "chat_template_kwargs": b.thinking()}
}

func (b *Llama) thinking() map[string]any { return map[string]any{"enable_thinking": b.config.Think} }

// sampled are the options of a question: the sampling of the publisher, with a seed for each pass.
func (b *Llama) sampled(pass int) map[string]any {
	o := maps.Clone(b.config.Sampling)
	if o == nil {
		o = map[string]any{}
	}
	if t, ok := o["temp"]; ok { // the name of the llama-server option, not the one of the request
		delete(o, "temp")
		o["temperature"] = t
	}
	o["seed"] = pass
	o["chat_template_kwargs"] = b.thinking()
	return o
}

// limited asks with the room that an answer may take: base, or thinkTokens for a model that thinks, never beyond the
// context. A model that spends base on thinking although asked not to is asked again, as one that thinks: its answer is
// slow, not missing. It is not remembered: a trial that resumes must measure the same thing.
func (b *Llama) limited(prompt, base int, ask func(limit int) (chat.Reply, error)) (chat.Reply, error) {
	room := b.room(prompt)
	limit := min(base, room)
	if b.config.Think {
		limit = min(thinkTokens, room)
	}
	r, err := ask(limit)
	if err == nil && r.Cut && r.ThinkTokens > 0 && limit < min(thinkTokens, room) {
		return ask(min(thinkTokens, room))
	}
	return r, err
}

func (b *Llama) context() int {
	if b.loaded.Ctx > 0 {
		return b.loaded.Ctx
	}
	return b.config.Ctx
}

// room is what is left of the context after a prompt.
func (b *Llama) room(prompt int) int { return b.context() - prompt - templateRoom }

// check asks for something trivial: a card or an engine that computes wrong writes nonsense, nothing, or the same word
// without end.
func (b *Llama) check(ctx context.Context, s Step) (Reading, error) {
	text, want := checkText(s.Lang)
	r, err := b.limited(len(text), checkTokens, func(limit int) (chat.Reply, error) {
		return b.client.Ask(ctx, chat.Request{Messages: user(text), MaxTokens: limit, Options: b.greedy()})
	})
	if err != nil {
		return Reading{}, err
	}
	out := readingOf(r)
	out.Answer, _ = json.Marshal(r.Text)
	if !r.Cut && strings.Contains(" "+chat.Norm(r.Text)+" ", " "+want+" ") {
		one := 1.0
		out.State, out.Partial = sandbox.Passed, &one
		return out, nil
	}
	out.fail("")
	out.Fault = fault.New("engine.gibberish", nil, "answer", shorten(r.Text, 200))
	return out, nil
}

// speed times a reading and a writing. A model that writes nothing has no speed.
func (b *Llama) speed(ctx context.Context, text string, tokens int) (Reading, error) {
	r, err := b.client.Ask(ctx, chat.Request{Messages: user(text), MaxTokens: tokens, Options: b.greedy()})
	if err != nil {
		return Reading{}, err
	}
	out := readingOf(r)
	if r.FirstS < 0 {
		out.Fault = fault.New("engine.gibberish", nil, "answer", "")
	}
	return out, nil
}

func (b *Llama) read(ctx context.Context, s Step) (Reading, error) {
	target, err := strconv.Atoi(s.Item)
	if err != nil || target <= 0 {
		return Reading{}, fmt.Errorf("read: %q is not a number of tokens", s.Item)
	}
	if b.room(target) < readTokens {
		return Reading{}, fmt.Errorf("read: %d tokens do not fit in the context", target)
	}
	text, _, err := b.fill(ctx, target, func(words int) string { return readText(s, target, words) })
	if err != nil {
		return Reading{}, err
	}
	return b.speed(ctx, text, readTokens)
}

// fill finds the number of words that makes a text of 97 to 100 % of target tokens, as the engine counts them.
func (b *Llama) fill(ctx context.Context, target int, build func(words int) string) (text string, tokens int, err error) {
	words := target * 10 / 24 // 2.4 tokens in a word, to begin with
	for range 8 {
		words = max(words, 1)
		next := build(words)
		n, err := b.client.Tokens(ctx, next)
		if err != nil {
			return "", 0, err
		}
		if n <= 0 {
			return "", 0, errors.New("the engine does not count tokens")
		}
		if n <= target && n > tokens {
			text, tokens = next, n
		}
		if n <= target && n*100 >= target*97 {
			return text, tokens, nil
		}
		words = words * target / n * 99 / 100
	}
	if tokens == 0 {
		return "", 0, fmt.Errorf("no text of %d tokens can be made", target)
	}
	return text, tokens, nil
}

// needles hides five codes in a text that fills the window, and asks for them.
func (b *Llama) needles(ctx context.Context, s Step) (Reading, error) {
	window, err := strconv.Atoi(s.Item)
	if err != nil || window < 1000 {
		return Reading{}, fmt.Errorf("needles: %q is not the size of a window", s.Item)
	}
	text, tokens, err := b.fill(ctx, window*needlesFill/100, func(words int) string { return needlesText(s, window, words) })
	if err != nil {
		return Reading{}, err
	}
	if b.room(tokens) < minAnswer {
		return Reading{}, fmt.Errorf("needles: a window of %d does not fit in the context", window)
	}
	r, err := b.limited(tokens, longTokens, func(limit int) (chat.Reply, error) {
		return b.client.Ask(ctx, chat.Request{Messages: user(text), MaxTokens: limit, Options: b.greedy()})
	})
	if err != nil {
		return Reading{}, err
	}
	out, found := readingOf(r), 0
	out.Answer, _ = json.Marshal(r.Text)
	said := digitGaps.ReplaceAllString(r.Text, "$1") // "48 213" is 48213
	for _, code := range hiddenCodes(s, window) {
		if strings.Contains(said, code) || strings.Contains(r.Text, code) {
			found++
		}
	}
	partial := float64(found) / float64(len(depths))
	out.State, out.Partial, out.Detail = sandbox.Failed, &partial, fmt.Sprintf("%d/%d", found, len(depths))
	switch {
	case found >= needlesToFind:
		out.State = sandbox.Passed
	case r.Cut && r.WriteTokens-r.ThinkTokens < needlesAnswer: // no room to say the rest: it may not have forgotten it
		out.State, out.Partial = sandbox.Unscored, nil
	}
	return out, nil
}

func (b *Llama) question(ctx context.Context, s Step) (Reading, judge, error) {
	q, err := b.deps.Bank.Question(s.Item, s.Lang)
	if err != nil {
		return Reading{}, nil, err
	}
	prompt, err := b.client.Tokens(ctx, asText(q))
	if err != nil {
		return Reading{}, nil, err
	}
	if b.room(prompt) < minAnswer { // too long for this context, whatever the model
		r := unread()
		r.WallS, r.ReadTokens, r.State, r.Detail = 0, prompt, sandbox.Unscored, "the question does not fit in the context"
		return r, nil, nil
	}
	var episode []chat.Turn
	r, err := b.limited(prompt, q.limit(), func(limit int) (r chat.Reply, err error) {
		request := chat.Request{Messages: q.Messages, Tools: q.Tools, MaxTokens: limit, Options: b.sampled(s.Pass)}
		if len(q.Tools) == 0 {
			return b.client.Ask(ctx, request)
		}
		episode, r, err = b.client.RunTools(ctx, request, q.Results, q.MaxSteps, b.context())
		return r, err
	})
	if err != nil {
		return Reading{}, nil, err
	}
	out, empty := readingOf(r), r.Text == ""
	if len(q.Tools) == 0 {
		out.Answer, err = json.Marshal(r.Text)
	} else {
		out.Answer, err = json.Marshal(episode)
		for _, turn := range episode {
			empty = empty && len(turn.ToolCalls) == 0
		}
	}
	if err != nil {
		return Reading{}, nil, err
	}
	if empty { // some scorers would accept it
		out.fail("no answer")
		return out, nil, nil
	}
	return out, func(ctx context.Context, out *Reading) error {
		verdicts, err := b.score(ctx, []scoring.Item{q.Item(out.Answer)})
		if err != nil {
			return err
		}
		out.State, out.Partial, out.Detail = verdicts[0].State, verdicts[0].Partial, verdicts[0].Detail
		return nil
	}, nil
}

// limit is the room of an answer without thinking.
func (q Asked) limit() int {
	if q.MaxTokens > 0 {
		return q.MaxTokens
	}
	switch q.Item(json.RawMessage(`""`)).Category {
	case "code", "reasoning":
		return longTokens
	}
	return answerTokens
}

// asText gives about what the model will read, to count it.
func asText(q Asked) string {
	var b strings.Builder
	for _, m := range q.Messages {
		var message struct {
			Content string `json:"content"`
		}
		if json.Unmarshal(m, &message) != nil || message.Content == "" {
			b.Write(m)
		}
		b.WriteString(message.Content + "\n")
	}
	for _, t := range q.Tools {
		b.Write(t)
	}
	return b.String()
}
