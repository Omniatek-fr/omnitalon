package chat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// serve answers each request of the chat API with the next body.
func serve(t *testing.T, asked *[]map[string]any, bodies ...string) *Client {
	t.Helper()
	n := 0
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		if asked != nil {
			*asked = append(*asked, body)
		}
		answer := bodies[min(n, len(bodies)-1)]
		n++
		if code, rest, ok := strings.Cut(answer, "!"); ok {
			w.WriteHeader(map[string]int{"500": 500, "400": 400}[code])
			answer = rest
		}
		fmt.Fprint(w, answer)
	}))
	t.Cleanup(s.Close)
	return New(s.URL+"/", NewMeter())
}

const (
	hello = `data: {"choices":[{"delta":{"role":"assistant","content":null}}],"prompt_progress":{"total":20,"cache":4,"processed":20,"time_ms":10}}

data: {"choices":[{"delta":{"content":"Hel"}}]}

data: {"choices":[{"delta":{"content":"lo"}}]}

`
	stop  = "data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}]}\n\n"
	count = "data: {\"choices\":[],\"usage\":{\"prompt_tokens\":20,\"completion_tokens\":3},\"timings\":{\"cache_n\":4}}\n\ndata: [DONE]\n\n"
)

func TestAsk(t *testing.T) {
	var asked []map[string]any
	c := serve(t, &asked, hello+stop+count)
	r, err := c.Ask(t.Context(), Request{MaxTokens: 9, Options: map[string]any{"seed": 2}})
	if err != nil {
		t.Fatal(err)
	}
	if r.Text != "Hello" || r.Cut || r.PromptTokens != 20 || r.FreshTokens != 16 || r.WriteTokens != 3 || r.ReadTPS() <= 0 {
		t.Errorf("reply: %+v", r)
	}
	if asked[0]["seed"] != 2.0 || asked[0]["max_tokens"] != 9.0 || asked[0]["stream"] != true {
		t.Errorf("request: %v", asked[0])
	}
}

// A stream that is cut, not counted or in error is never a measure.
func TestStreamErrors(t *testing.T) {
	broken := `{"error":{"code":500,"message":"The model produced output that does not match the expected peg-native format"}}`
	for name, tc := range map[string]struct {
		body   string
		output bool // the model is at fault
	}{
		"cut":       {hello, false},
		"not count": {hello + stop, false},
		"HTTP 500":  {"500!" + `{"error":{"message":"no"}}`, false},
		"announced": {hello + `data: {"error":{"code":500,"message":"out of memory"}}` + "\n\n" + stop + count, false},
		"garbage":   {hello + "data: {oops\n\n" + stop + count, false},
		"output":    {hello + "data: " + broken + "\n\n", true},
	} {
		_, err := serve(t, nil, tc.body).Ask(t.Context(), Request{})
		if err == nil || errors.Is(err, ErrOutput) != tc.output {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestSplit(t *testing.T) {
	for in, want := range map[string][2]string{
		" yes ":                          {"yes", ""},
		"<think>hm</think>\n42":          {"42", "<think>hm"},
		"hm</think> 42":                  {"42", "hm"},
		"<think>never ends":              {"", "<think>never ends"},
		"<|channel|>analysis x<|end|>42": {"42", "<|channel|>analysis x<|end|>"},
	} {
		if text, thinking := split(in); text != want[0] || thinking != want[1] {
			t.Errorf("%q: %q, %q", in, text, thinking)
		}
	}
	r := Reply{WriteTokens: 100}
	r.setText("1234567890", strings.Repeat("x", 30), 0)
	if r.ThinkTokens != 75 {
		t.Errorf("tokens of thinking: %d", r.ThinkTokens)
	}
}

func whole(content, calls string) string {
	return `{"choices":[{"finish_reason":"stop","message":{"content":` + content + `,"tool_calls":[` + calls + `]}}],` +
		`"usage":{"prompt_tokens":100,"completion_tokens":10},"timings":{"cache_n":0,"prompt_ms":100,"predicted_ms":500}}`
}

func TestRunTools(t *testing.T) {
	var asked []map[string]any
	c := serve(t, &asked,
		whole("null", `{"id":"a","function":{"name":"weather","arguments":"{\"City\":\"Orléans\",\"days\":\"2\"}"}},{"function":{"name":"weather","arguments":"{\"city\":\"Metz\"}"}}`),
		whole(`"Rain."`, ""))
	results := []ToolResult{{Name: "weather", When: map[string]any{"city": "orleans", "days": int64(2)}, Result: "rain"}}
	episode, r, err := c.RunTools(t.Context(), Request{MaxTokens: 50, Tools: []json.RawMessage{[]byte(`{}`)}}, results, 0, 4096)
	if err != nil {
		t.Fatal(err)
	}
	if len(episode) != 2 || len(episode[0].ToolCalls) != 2 || episode[1].Content != "Rain." || r.WriteTokens != 20 ||
		r.FirstS != 0.1 || r.ReadTPS() != 1000 || r.Text != "Rain." {
		t.Errorf("episode %+v, reply %+v", episode, r)
	}
	sent := asked[1]["messages"].([]any)
	if len(sent) != 3 || sent[1].(map[string]any)["content"] != "rain" || sent[2].(map[string]any)["content"] != noResult {
		t.Errorf("messages sent back: %v", sent)
	}
	if text, _ := json.Marshal(episode[1]); string(text) != `{"tool_calls":[],"content":"Rain."}` {
		t.Errorf("not what the scorers read: %s", text)
	}

	// A model that never stops calling.
	asked = nil
	c = serve(t, &asked, whole("null", `{"function":{"name":"weather","arguments":"{}"}}`))
	if episode, _, err := c.RunTools(t.Context(), Request{}, nil, 0, 4096); err != nil || len(episode) != 6 {
		t.Errorf("%d turns, %v", len(episode), err)
	}
	// A conversation that fills the context.
	if episode, r, err := c.RunTools(t.Context(), Request{}, nil, 0, 400); err != nil || len(episode) != 1 || !r.Cut {
		t.Errorf("%d turns, cut %v, %v", len(episode), r.Cut, err)
	}
}

func TestMatchWhen(t *testing.T) {
	for _, tc := range []struct {
		got, want any
		ok        bool
	}{
		{"Été 2024", "ete 2024", true}, {"1 234,50", 1234.5, true}, {"1,234.50", 1234.5, true}, {"1,234", 1234, true},
		{json.Number("3"), int64(3), true}, {"three", 3, false}, {"yes", true, true}, {"no", false, true}, {"no", true, false},
		{nil, "x", false}, {json.Number("12"), "12", true}, {"Paris", "Lyon", false},
	} {
		if MatchWhen(map[string]any{"The Key": tc.got}, map[string]any{"the_key": tc.want}) != tc.ok {
			t.Errorf("%v and %v", tc.got, tc.want)
		}
	}
}

func TestMeter(t *testing.T) {
	now := time.Now()
	m := NewMeter()
	m.now = func() time.Time { return now }
	m.Phase("load")
	now = now.Add(time.Hour) // a long start is not a slow model
	if _, slow := m.Slow(2, 30*time.Second); slow || m.Now().Phase != "load" {
		t.Error("a start seen as slow")
	}
	m.begin("read")
	now = now.Add(10 * time.Second)
	m.read(1000, 10)
	if s := m.Now(); s != (Snapshot{"read", 100, 1000}) {
		t.Errorf("reading: %+v", s)
	}
	for i := range 41 { // 4 tokens per second
		m.wrote(i+1, i < 5)
		now = now.Add(250 * time.Millisecond)
	}
	if s := m.Now(); s.Phase != "write" || s.TPS < 3.5 || s.TPS > 4.5 || s.Tokens != 41 {
		t.Errorf("writing: %+v", s)
	}
	m.end()
	if _, slow := m.Slow(8, 30*time.Second); slow {
		t.Error("10 s of writing are not 30")
	}
	m.begin("write")
	m.block(100, 25) // 4 per second too, in one piece
	if v, slow := m.Slow(8, 30*time.Second); !slow || v < 3.5 || v > 4.5 {
		t.Errorf("slow: %v, %v", v, slow)
	}
	if _, slow := m.Slow(2, 30*time.Second); slow {
		t.Error("4 tokens per second are above 2")
	}
	m.begin("read")
	m.wrote(1, false)
	now = now.Add(time.Minute) // the model stops in the middle of its answer
	if _, slow := m.Slow(2, 30*time.Second); !slow {
		t.Error("a silent model is slow")
	}
}

func TestAskStopsWithTheContext(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, hello)
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	defer s.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	begin := time.Now()
	if _, err := New(s.URL, NewMeter()).Ask(ctx, Request{}); err == nil || time.Since(begin) > time.Second {
		t.Errorf("%v after %v", err, time.Since(begin))
	}
}
