// Package chat talks to the model server: one question at a time, timed and followed while the answer is written.
package chat

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"regexp"
	"strings"
	"time"
)

// ErrOutput means that the engine could not read what the model wrote, a broken tool call for instance: the engine works
// and the model is at fault.
var ErrOutput = errors.New("the model wrote an answer that the engine cannot read")

// Client talks to one server. It asks one question at a time.
type Client struct {
	base  string
	meter *Meter
	http  http.Client // no time limit: the caller cancels the context, and Meter.Idle tells how long nothing has come
}

// New makes a client of the server at base ("http://127.0.0.1:21200"), which writes what it sees to meter.
func New(base string, meter *Meter) *Client {
	return &Client{base: strings.TrimRight(base, "/"), meter: meter}
}

type Request struct {
	Messages  []json.RawMessage
	Tools     []json.RawMessage
	MaxTokens int
	Options   map[string]any // other fields of the request: temperature, seed, cache_prompt...
}

type ToolCall struct {
	ID   string
	Name string
	Args map[string]any
}

// Reply is an answer and its times. A value that could not be read is -1.
type Reply struct {
	Text     string // without the thinking
	Thinking string
	Calls    []ToolCall
	Cut      bool // stopped by the length limit

	PromptTokens int
	FreshTokens  int     // part of the prompt really read: the rest was in the cache of the engine
	WriteTokens  int     // thinking included
	ThinkTokens  int     // share of WriteTokens, by the length of the texts
	FirstS       float64 // until the first word; of the first turn when there are several
	ReadS        float64 // spent reading: the same, and the sum of the turns when there are several
	WriteS       float64 // from the first word to the end
	WallS        float64
}

// ReadTPS is the reading speed. It counts the wait for the first word, as the user does.
func (r Reply) ReadTPS() float64 {
	if r.ReadS <= 0 || r.FreshTokens <= 0 {
		return -1
	}
	return float64(r.FreshTokens) / r.ReadS
}

// WriteTPS is the writing speed. The first token belongs to the reading.
func (r Reply) WriteTPS() float64 {
	if r.WriteS <= 0 || r.WriteTokens < 2 {
		return -1
	}
	return float64(r.WriteTokens-1) / r.WriteS
}

type usage struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
}

type timings struct {
	CacheN      int     `json:"cache_n"`
	PromptMS    float64 `json:"prompt_ms"`
	PredictedN  int     `json:"predicted_n"`
	PredictedMS float64 `json:"predicted_ms"`
}

type message struct {
	Content   string `json:"content"`
	Reasoning string `json:"reasoning_content"`
	ToolCalls []struct {
		ID       string `json:"id"`
		Function struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		} `json:"function"`
	} `json:"tool_calls"`
}

// event is one message of a stream.
type event struct {
	Choices []struct {
		Delta        message `json:"delta"`
		FinishReason string  `json:"finish_reason"`
	} `json:"choices"`
	Usage    *usage   `json:"usage"`
	Timings  *timings `json:"timings"`
	Progress *struct {
		Cache     int     `json:"cache"`
		Processed int     `json:"processed"`
		TimeMS    float64 `json:"time_ms"`
	} `json:"prompt_progress"`
	Error json.RawMessage `json:"error"`
}

// Ask sends a question without tools and follows the answer while it is written. An answer that the engine did not finish
// or did not count is an error; an empty answer is not.
func (c *Client) Ask(ctx context.Context, q Request) (Reply, error) {
	begin := time.Now()
	c.meter.begin("read")
	defer c.meter.end()
	resp, err := c.complete(ctx, q, map[string]any{"stream": true, "return_progress": true, "timings_per_token": true,
		"stream_options": map[string]any{"include_usage": true}})
	if err != nil {
		return Reply{}, err
	}
	defer resp.Body.Close()

	var text, thinking strings.Builder
	var first, last time.Time
	var count *usage
	var times timings
	pieces, reason := 0, ""
	err = events(resp.Body, func(e event) {
		if e.Usage != nil {
			count = e.Usage
		}
		if e.Timings != nil {
			times = *e.Timings
		}
		if e.Progress != nil {
			c.meter.read(e.Progress.Processed-e.Progress.Cache, e.Progress.TimeMS/1000)
		}
		if len(e.Choices) == 0 {
			return
		}
		piece := e.Choices[0]
		if piece.Delta.Content != "" || piece.Delta.Reasoning != "" {
			text.WriteString(piece.Delta.Content)
			thinking.WriteString(piece.Delta.Reasoning)
			if first.IsZero() {
				first = time.Now()
			}
			pieces++ // without timings, one piece is about one token
			c.meter.wrote(max(pieces, times.PredictedN), piece.Delta.Content == "")
		}
		if piece.FinishReason != "" {
			reason, last = piece.FinishReason, time.Now()
		}
	})
	if err != nil {
		return Reply{}, err
	}
	if reason == "" || count == nil {
		return Reply{}, errors.New("the engine cut its answer short")
	}
	r := Reply{PromptTokens: count.PromptTokens, FreshTokens: count.PromptTokens - times.CacheN, WriteTokens: count.CompletionTokens,
		Cut: reason == "length", FirstS: -1, ReadS: -1, WriteS: -1, WallS: time.Since(begin).Seconds()}
	if !first.IsZero() {
		r.FirstS = first.Sub(begin).Seconds()
		r.ReadS, r.WriteS = r.FirstS, last.Sub(first).Seconds()
	}
	r.setText(text.String(), thinking.String(), 0)
	return r, nil
}

// askTools sends a question with tools. The answer comes in one piece: while a call is being written, the engine can change
// its mind about what it already sent, and it then stops the stream with an error.
func (c *Client) askTools(ctx context.Context, q Request) (Reply, error) {
	begin := time.Now()
	c.meter.begin("write")
	c.meter.hide(q.MaxTokens) // the engine says nothing before the end
	defer c.meter.end()
	resp, err := c.complete(ctx, q, map[string]any{"tools": q.Tools})
	if err != nil {
		return Reply{}, err
	}
	defer resp.Body.Close()
	var body struct {
		Choices []struct {
			FinishReason string  `json:"finish_reason"`
			Message      message `json:"message"`
		} `json:"choices"`
		Usage   *usage   `json:"usage"`
		Timings *timings `json:"timings"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return Reply{}, fmt.Errorf("the answer of the engine is not readable: %w", err)
	}
	if len(body.Choices) == 0 || body.Usage == nil {
		return Reply{}, errors.New("the engine gave no answer")
	}
	r := Reply{PromptTokens: body.Usage.PromptTokens, FreshTokens: body.Usage.PromptTokens, WriteTokens: body.Usage.CompletionTokens,
		Cut: body.Choices[0].FinishReason == "length", FirstS: -1, ReadS: -1, WriteS: -1, WallS: time.Since(begin).Seconds()}
	if t := body.Timings; t != nil {
		r.FreshTokens -= t.CacheN
		r.FirstS = t.PromptMS / 1000
		r.ReadS, r.WriteS = r.FirstS, t.PredictedMS/1000
		c.meter.block(r.WriteTokens, r.WriteS)
	}
	said, calls := body.Choices[0].Message, 0
	for i, call := range said.ToolCalls {
		id := call.ID
		if id == "" {
			id = fmt.Sprintf("call_%d", i)
		}
		calls += len(call.Function.Name) + len(call.Function.Arguments)
		r.Calls = append(r.Calls, ToolCall{ID: id, Name: call.Function.Name, Args: arguments(call.Function.Arguments)})
	}
	r.setText(said.Content, said.Reasoning, calls)
	return r, nil
}

// setText separates the thinking from the answer. other is the length of what was written besides them.
func (r *Reply) setText(content, thinking string, other int) {
	text, inside := split(content)
	r.Text, r.Thinking = text, strings.TrimSpace(thinking+inside)
	if thought := float64(len(thinking) + len(inside)); r.Thinking != "" {
		r.ThinkTokens = int(math.Round(float64(r.WriteTokens) * thought / (thought + float64(len(text)+other))))
	}
}

var channel = regexp.MustCompile(`(?is)<\|channel\|>analysis.*?<\|end\|>`)

// split separates the answer from the thinking that a server left in it. A text that stops inside the thinking holds no
// answer.
func split(content string) (answer, thinking string) {
	answer = channel.ReplaceAllStringFunc(content, func(s string) string { thinking += s; return "" })
	low := strings.ToLower(answer) // only used when it keeps the positions
	if len(low) != len(answer) {
		low = answer
	}
	if i := strings.LastIndex(low, "</think>"); i >= 0 {
		return strings.TrimSpace(answer[i+len("</think>"):]), thinking + answer[:i]
	}
	if strings.HasPrefix(strings.TrimSpace(low), "<think>") {
		return "", thinking + answer
	}
	return strings.TrimSpace(answer), thinking
}

// complete sends a question.
func (c *Client) complete(ctx context.Context, q Request, more map[string]any) (*http.Response, error) {
	body := map[string]any{"model": "local", "messages": q.Messages, "max_tokens": q.MaxTokens}
	for _, fields := range []map[string]any{q.Options, more} {
		for k, v := range fields {
			body[k] = v
		}
	}
	return c.post(ctx, "/v1/chat/completions", body)
}

func (c *Client) post(ctx context.Context, path string, body any) (*http.Response, error) {
	data, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+path, bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		defer resp.Body.Close()
		said, _ := io.ReadAll(io.LimitReader(resp.Body, 1000))
		return nil, engineError(fmt.Sprintf("HTTP %d: %s", resp.StatusCode, said))
	}
	return resp, nil
}

// engineError is an error that the engine announced. The sentence is the one of llama.cpp (common/chat.cpp, b13368).
func engineError(said string) error {
	if strings.Contains(said, "model produced output that does not match") {
		return fmt.Errorf("%w: %s", ErrOutput, said)
	}
	return errors.New("the engine reports an error: " + said)
}

// events reads a stream to its end, or to the first error that the engine announces.
func events(body io.Reader, each func(event)) error {
	lines := bufio.NewScanner(body)
	lines.Buffer(make([]byte, 1<<16), 1<<26)
	for lines.Scan() {
		data, ok := strings.CutPrefix(strings.TrimSpace(lines.Text()), "data:")
		if !ok || strings.TrimSpace(data) == "[DONE]" {
			continue
		}
		var e event
		if err := json.Unmarshal([]byte(data), &e); err != nil {
			return fmt.Errorf("the stream of the engine is not readable: %w", err)
		}
		if len(e.Error) > 0 && string(e.Error) != "null" {
			return engineError(fmt.Sprintf("%.1000s", e.Error))
		}
		each(e)
	}
	return lines.Err()
}

// arguments reads those of a tool call: usually a text that holds JSON. What cannot be read is kept under "_raw".
func arguments(raw json.RawMessage) map[string]any {
	text := string(raw)
	var inside string
	if json.Unmarshal(raw, &inside) == nil {
		text = inside
	}
	if strings.TrimSpace(text) == "" {
		return map[string]any{}
	}
	dec := json.NewDecoder(strings.NewReader(text))
	dec.UseNumber()
	var v any
	if dec.Decode(&v) != nil {
		return map[string]any{"_raw": text}
	}
	if m, ok := v.(map[string]any); ok {
		return m
	}
	return map[string]any{"_value": v}
}

// Tokens counts the tokens of a text, as the loaded model does.
func (c *Client) Tokens(ctx context.Context, text string) (int, error) {
	resp, err := c.post(ctx, "/tokenize", map[string]string{"content": text})
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	var body struct {
		Tokens []json.RawMessage `json:"tokens"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return 0, fmt.Errorf("the engine does not count tokens: %w", err)
	}
	return len(body.Tokens), nil
}

// Healthy tells whether the server still answers.
func (c *Client) Healthy(ctx context.Context) bool {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+"/health", nil)
	if err != nil {
		return false
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return false
	}
	resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}
