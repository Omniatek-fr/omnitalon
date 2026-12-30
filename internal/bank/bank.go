// Package bank holds the questions asked to the models, in French and in English, with what the scorers need to judge the
// answers. docs/bank.md tells how to write them.
package bank

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/Omniatek-fr/omnitalon/internal/scoring"
)

// Bank is one version of the questions, sorted by id.
type Bank struct {
	Version   string // two results compare only on the same version, language and fingerprint
	Canary    string // asks not to train on the files that hold it; never shown to a model
	Questions []Question

	needs map[string]need
}

// Question exists in both languages, and asks the same thing in each of them.
type Question struct {
	ID       string // <family>.<name>
	Family   string
	Level    string // "easy" | "medium" | "hard"
	Skill    string // what it measures, in a few words
	Document string // name of the long text it is about, "" when there is none
	FR, EN   Text

	file           string // it comes from
	answerDiffers  string // why the two languages have different answers
	maxSteps       int
	maxTokens      int
	maxThinkTokens int
}

// Text is a question in one language.
type Text struct {
	Title    string    `json:"title"`
	System   string    `json:"system"`
	Messages []Message `json:"messages"` // what was said before the prompt
	Source   string    `json:"source"`   // text that the model reads first; the one of the document when there is one
	Prompt   string    `json:"prompt"`
	Tools    []Tool    `json:"tools"`
	Results  []Result  `json:"results"`

	Check          json.RawMessage `json:"check"` // what the scorers read
	Reference      string          `json:"reference"`
	ReferenceTurns []Turn          `json:"reference_turns"`
	Good           []string        `json:"good"` // other answers that must pass
	GoodTurns      [][]Turn        `json:"good_turns"`
	Wrong          []Wrong         `json:"wrong"`
}

type Message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// Tool is a function offered to the model.
type Tool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Properties  map[string]any `json:"properties"` // JSON schema of each argument
	Required    []string       `json:"required"`
}

// Result is what a tool answers. The first result with the name of the call, and whose When matches its arguments, is the
// one to give.
type Result struct {
	Name   string         `json:"name"`
	When   map[string]any `json:"when,omitempty"` // arguments that the call must have, plain values
	Result string         `json:"result"`
}

// Turn is one reply of the model in a question with tools.
type Turn struct {
	Calls   []Call `json:"calls"`
	Content string `json:"content"`
}

type Call struct {
	Name string         `json:"name"`
	Args map[string]any `json:"args"`
}

// Wrong is an answer that must fail, for this cause.
type Wrong struct {
	Answer string `json:"answer"`
	Turns  []Turn `json:"turns"`
	Cause  string `json:"cause"`
}

type need struct {
	Families []string `toml:"families"`
	Triage   []string `toml:"triage"`
}

// ForNeed gives the questions of a need, sorted by id: the questions about one document follow each other, so that the
// engine reads it once.
func (b *Bank) ForNeed(need string) []Question {
	var out []Question
	for _, q := range b.Questions {
		if slices.Contains(b.needs[need].Families, q.Family) {
			out = append(out, q)
		}
	}
	return out
}

// Triage gives the questions that put the weak models of a need aside. All of them are in ForNeed too.
func (b *Bank) Triage(need string) []Question {
	var out []Question
	for _, id := range b.needs[need].Triage {
		if q, ok := b.Get(id); ok {
			out = append(out, q)
		}
	}
	return out
}

func (b *Bank) Get(id string) (Question, bool) {
	i, ok := slices.BinarySearchFunc(b.Questions, id, func(q Question, id string) int { return strings.Compare(q.ID, id) })
	if !ok {
		return Question{}, false
	}
	return b.Questions[i], true
}

// Fingerprint changes with anything that a model reads, or that judges it, in this language.
func (b *Bank) Fingerprint(lang string) string {
	h := sha256.New()
	enc := json.NewEncoder(h)
	for _, q := range b.Questions {
		messages, _ := q.Messages(lang)
		enc.Encode([]any{q.ID, messages, q.Tools(lang), q.Results(lang), q.text(lang).Check, q.maxSteps, q.maxTokens, q.maxThinkTokens})
	}
	return hex.EncodeToString(h.Sum(nil))[:12]
}

// text falls back to English: Messages is the one that refuses an unknown language.
func (q Question) text(lang string) Text {
	if lang == "fr" {
		return q.FR
	}
	return q.EN
}

// lastLine is what the scorers of these types look for. The word ANSWER is the same in both languages. The end tells that the
// length is limited: some models find the result, then check it again and again until they are cut off.
var lastLine = map[string]map[string]string{
	"en": {
		"number": "The last line of the reply must have this form: `ANSWER: <number>` (the number alone). Write it as soon as you have the result: a reply that is too long gets cut off.",
		"choice": "The last line of the reply must have this form: `ANSWER: <letter>` (the letter alone). Write it as soon as you have the result: a reply that is too long gets cut off.",
		"text":   "The last line of the reply must have this form: `ANSWER: <answer>` (the answer alone). Write it as soon as you have the result: a reply that is too long gets cut off.",
	},
	"fr": {
		"number": "La dernière ligne de la réponse doit avoir cette forme : `ANSWER: <nombre>` (le nombre seul). Écris-la dès que tu as le résultat : une réponse trop longue est coupée.",
		"choice": "La dernière ligne de la réponse doit avoir cette forme : `ANSWER: <lettre>` (la lettre seule). Écris-la dès que tu as le résultat : une réponse trop longue est coupée.",
		"text":   "La dernière ligne de la réponse doit avoir cette forme : `ANSWER: <réponse>` (la réponse seule). Écris-la dès que tu as le résultat : une réponse trop longue est coupée.",
	},
}

// Messages gives the conversation to send, in the format of the OpenAI API: system, earlier messages, prompt. The source or
// the document goes at the head of the first message of the user.
func (q Question) Messages(lang string) ([]json.RawMessage, error) {
	if lastLine[lang] == nil {
		return nil, fmt.Errorf("question %s: no language %q", q.ID, lang)
	}
	t := q.text(lang)
	var list []Message
	if t.System != "" {
		list = append(list, Message{"system", t.System})
	}
	first := len(list)
	prompt := t.Prompt
	if line := lastLine[lang][checkType(t.Check)]; line != "" {
		prompt += "\n\n" + line
	}
	list = append(append(list, t.Messages...), Message{"user", prompt})
	if t.Source != "" {
		list[first].Content = "<document>\n" + t.Source + "\n</document>\n\n" + list[first].Content
	}
	out := make([]json.RawMessage, len(list))
	for i, m := range list {
		var err error
		if out[i], err = json.Marshal(m); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// Tools gives the functions offered to the model, in the format of the OpenAI API, or nil.
func (q Question) Tools(lang string) []json.RawMessage {
	var out []json.RawMessage
	for _, t := range q.text(lang).Tools {
		properties, required := t.Properties, t.Required
		if properties == nil {
			properties = map[string]any{} // some chat templates fail without it
		}
		if required == nil {
			required = []string{}
		}
		raw, _ := json.Marshal(map[string]any{"type": "function", "function": map[string]any{ // plain values: it cannot fail
			"name": t.Name, "description": t.Description,
			"parameters": map[string]any{"type": "object", "properties": properties, "required": required}}})
		out = append(out, raw)
	}
	return out
}

// Results gives what the tools answer to the model.
func (q Question) Results(lang string) []Result { return q.text(lang).Results }

// MaxSteps is the number of replies that a model may give in a question with tools.
func (q Question) MaxSteps() int { return q.maxSteps }

// MaxTokens is the length limit of one reply.
func (q Question) MaxTokens(think bool) int {
	if think {
		return q.maxThinkTokens
	}
	return q.maxTokens
}

// Item is what scoring.Score judges. The answer is a JSON string or, for a question with tools, the list of the replies:
// [{"tool_calls": [{"name", "args"}], "content"}]. The caller fails an empty answer by itself: a scorer could accept it.
func (q Question) Item(lang string, answer json.RawMessage) scoring.Item {
	t := q.text(lang)
	task, _ := json.Marshal(map[string]any{"id": q.ID, "prompt": t.Prompt, "source": t.Source, "check": t.Check})
	return scoring.Item{ID: q.ID, Category: q.Family, Task: task, Answer: plain(t.Check, answer)}
}

// A reply that is only the letter of an option, which some models give without the line that was asked.
var bareOption = regexp.MustCompile(`^[\s*_(]*([A-Za-z])(?:[\s*_).]*|[*_]*[).:][*_]*[ \t][^\n]*)$`)

// A hyphen that starts a line without the space of a list.
var tightBullet = regexp.MustCompile(`(?m)^([ \t]*)-(\pL)`)

// request finds, in a last message without a question mark, the ways to ask that the scorer does not know.
var request = regexp.MustCompile(`(?i)\bI(?:.ll| will|.d| would)?(?: just| still| also| first)? need (?:to know|you to)\b|\bonce you(?:.ve| have)? (?:provide|give|tell|choose|pick)` +
	`|\bbesoin de (?:savoir|connaître)\b|\bil (?:me |nous )(?:faut|faudrait|manque)\b|\bune fois que vous (?:m|nous)[^.!?\n]{0,10}(?:donn|indiqu|précis)`)

var italics = regexp.MustCompile(`(^|[^\pL\pN_*])\*([^\s*](?:[^*\n]*[^\s*])?)\*`)

// plain removes the typography that says nothing about the answer and that the scorers would trip on: the hyphen that does
// not break, which some models write everywhere, the curly apostrophe where texts are compared whole, and bold or italic
// marks when the question does not refuse them. It also writes in the form that the scorers read what a person understands
// anyway: a lone letter for an option, a hyphen stuck to its text, a request without a question mark. Code and queries stay
// as they are.
func plain(check, answer json.RawMessage) json.RawMessage {
	kind := checkType(check)
	if kind == "python" || kind == "sql" {
		return answer
	}
	marks := slices.Contains([]string{"regex", "summary", "constraints", "tools"}, kind) && !bytes.Contains(check, []byte(`"no_markdown"`))
	compared := kind == "text" || kind == "json"
	var tools struct{ Expect any }
	json.Unmarshal(check, &tools)
	asks := kind == "tools" && tools.Expect == "ask"
	edit := func(s string) string {
		s = strings.ReplaceAll(s, "\u2011", "-")
		if compared {
			s = strings.ReplaceAll(s, "’", "'")
		}
		if marks {
			s = italics.ReplaceAllString(strings.ReplaceAll(s, "**", ""), "$1$2")
		}
		switch {
		case kind == "choice":
			s = bareOption.ReplaceAllString(strings.TrimSpace(s), "ANSWER: $1")
		case kind == "summary" || kind == "constraints":
			s = tightBullet.ReplaceAllString(s, "$1- $2")
		case asks && !strings.Contains(s, "?") && request.MatchString(s):
			s += " ?"
		}
		return s
	}
	var text string
	var turns []struct {
		ToolCalls json.RawMessage `json:"tool_calls,omitempty"`
		Content   string          `json:"content"`
	}
	var out any
	if json.Unmarshal(answer, &text) == nil {
		out = edit(text)
	} else if json.Unmarshal(answer, &turns) == nil {
		for i := range turns {
			turns[i].Content = edit(turns[i].Content)
		}
		out = turns
	} else {
		return answer
	}
	raw, _ := json.Marshal(out)
	return raw
}

func checkType(check json.RawMessage) string {
	var c struct{ Type string }
	json.Unmarshal(check, &c)
	return c.Type
}

// episode writes turns as the scorer reads them.
func episode(turns []Turn) json.RawMessage {
	list := []map[string]any{}
	for _, t := range turns {
		calls := []Call{}
		for _, c := range t.Calls {
			if c.Args == nil {
				c.Args = map[string]any{}
			}
			calls = append(calls, c)
		}
		list = append(list, map[string]any{"tool_calls": calls, "content": t.Content})
	}
	raw, _ := json.Marshal(list)
	return raw
}
