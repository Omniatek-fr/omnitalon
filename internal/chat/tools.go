package chat

import (
	"context"
	"encoding/json"
)

// Call and Turn have the shape that the scorers read.
type Call struct {
	Name string         `json:"name"`
	Args map[string]any `json:"args"`
}

type Turn struct {
	ToolCalls []Call `json:"tool_calls"`
	Content   string `json:"content"`
}

// ToolResult is a planned answer of a tool: the one for a call of Name whose arguments match When.
type ToolResult struct {
	Name   string         `json:"name"`
	When   map[string]any `json:"when"`
	Result string         `json:"result"`
}

const (
	noResult = `{"error": "no result available"}`
	maxTurns = 6
	margin   = 256 // tokens left free for what the chat template adds
)

func planned(results []ToolResult, name string, args map[string]any) string {
	for _, r := range results {
		if r.Name == name && MatchWhen(args, r.When) {
			return r.Result
		}
	}
	return noResult
}

// RunTools asks a question with tools and gives the planned results until the model stops calling, for at most turns turns
// (0, or more than 6: 6). ctxTokens is the context of the model: a conversation that fills it is Cut. The reply holds the
// sums of the turns, with FirstS of the first one and Text of the last one.
func (c *Client) RunTools(ctx context.Context, q Request, results []ToolResult, turns, ctxTokens int) ([]Turn, Reply, error) {
	if turns <= 0 || turns > maxTurns {
		turns = maxTurns
	}
	messages := append([]json.RawMessage(nil), q.Messages...)
	var episode []Turn
	var total Reply
	for n := range turns {
		q.Messages = messages
		r, err := c.askTools(ctx, q)
		if err != nil {
			return nil, Reply{}, err
		}
		if n == 0 {
			total = r
		} else {
			total.add(r)
		}
		turn := Turn{ToolCalls: []Call{}, Content: r.Text}
		calls := []map[string]any{}
		for _, call := range r.Calls {
			args, _ := json.Marshal(call.Args)
			turn.ToolCalls = append(turn.ToolCalls, Call{Name: call.Name, Args: call.Args})
			calls = append(calls, map[string]any{"id": call.ID, "type": "function",
				"function": map[string]any{"name": call.Name, "arguments": string(args)}})
		}
		episode = append(episode, turn)
		if len(calls) == 0 || r.Cut {
			break
		}
		said, _ := json.Marshal(map[string]any{"role": "assistant", "content": r.Text, "tool_calls": calls})
		messages = append(messages, said)
		added := 0
		for _, call := range r.Calls {
			result := planned(results, call.Name, call.Args)
			added += len(result) / 2 // a token is rarely shorter than two bytes
			answer, _ := json.Marshal(map[string]any{"role": "tool", "tool_call_id": call.ID, "name": call.Name, "content": result})
			messages = append(messages, answer)
		}
		room := ctxTokens - r.PromptTokens - r.WriteTokens - added - margin
		if room < margin {
			total.Cut = true
			break
		}
		q.MaxTokens = min(q.MaxTokens, room)
	}
	return episode, total, nil
}

func (r *Reply) add(next Reply) {
	r.Text, r.Calls, r.Cut = next.Text, next.Calls, next.Cut
	r.Thinking += next.Thinking
	r.PromptTokens += next.PromptTokens
	r.FreshTokens += next.FreshTokens
	r.WriteTokens += next.WriteTokens
	r.ThinkTokens += next.ThinkTokens
	r.WallS += next.WallS
	if r.ReadS < 0 || next.ReadS < 0 { // both come from the counters of the engine, or none
		r.ReadS, r.WriteS = -1, -1
		return
	}
	r.ReadS += next.ReadS
	r.WriteS += next.WriteS
}
