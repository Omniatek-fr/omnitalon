package bank

import (
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

// This file checks what can be read in a question without running anything.

const (
	minWrong        = 2
	minOptions      = 5
	minAsserts      = 3
	minLangWords    = 20
	maxPythonTime   = 20     // seconds, the default of the scorer
	minDocument     = 12_000 // characters: about 4 000 tokens
	maxDocument     = 56_000 // about 16 000 tokens
	announcedWithin = 40     // characters between a limit and the word "words" or "mots"
)

var familyType = map[string]string{"code": "python", "data": "sql", "summary": "summary", "tools": "tools"}

// checkSpec is every field that the scorers read.
type checkSpec struct {
	Type              string            `json:"type"`
	Answer            json.RawMessage   `json:"answer"`
	Tol               *float64          `json:"tol"`
	RelTol            *float64          `json:"rel_tol"`
	Accept            []string          `json:"accept"`
	Mode              string            `json:"mode"`
	All               []string          `json:"all"`
	None              []string          `json:"none"`
	Any               []string          `json:"any"`
	Expect            json.RawMessage   `json:"expect"` // a word for tools, a value for json
	Tests             string            `json:"tests"`
	Timeout           float64           `json:"timeout"`
	Setup             string            `json:"setup"`
	Reference         string            `json:"reference"`
	Ordered           bool              `json:"ordered"`
	Rules             []json.RawMessage `json:"rules"`
	Facts             []json.RawMessage `json:"facts"`
	Forbidden         []string          `json:"forbidden"`
	MaxWords          int               `json:"max_words"`
	NumbersFromSource bool              `json:"numbers_from_source"`
	AllowedNumbers    []float64         `json:"allowed_numbers"`
	Calls             []Call            `json:"calls"`
	MaxCalls          int               `json:"max_calls"`
	FreeCalls         []string          `json:"free_calls"`
	AllowedBeforeAsk  []string          `json:"allowed_before_ask"`
	FinalRegex        []string          `json:"final_regex"`
	FinalNone         []string          `json:"final_none"`
}

type ruleSpec struct {
	Kind         string   `json:"kind"`
	Min          *int     `json:"min"`
	Max          *int     `json:"max"`
	Exact        *int     `json:"exact"`
	All          []string `json:"all"`
	Any          []string `json:"any"`
	Text         string   `json:"text"`
	Char         string   `json:"char"`
	Lang         string   `json:"lang"`
	Pattern      string   `json:"pattern"`
	RequiredKeys []string `json:"required_keys"`
}

// keys are the fields that a check must have, then those that it may have.
type keys struct{ must, may string }

var checkKeys = map[string]keys{
	"number":        {"answer", "tol rel_tol"},
	"choice":        {"answer", ""},
	"text":          {"accept", "mode"},
	"regex":         {"", "all none any"},
	"json":          {"expect", ""},
	"python":        {"tests", "timeout"},
	"sql":           {"setup reference", "ordered"},
	"constraints":   {"rules", ""},
	"summary":       {"facts max_words", "forbidden numbers_from_source allowed_numbers rules"},
	"tools/call":    {"expect calls", "ordered forbidden max_calls free_calls final_regex final_none"},
	"tools/no_call": {"expect", "final_regex final_none"},
	"tools/ask":     {"expect", "allowed_before_ask final_regex final_none"},
}

var ruleKeys = map[string]keys{
	"word_count": {"", "min max"}, "char_count": {"", "min max"},
	"bullets": {"", "min max exact"}, "numbered": {"", "min max exact"}, "paragraphs": {"", "min max exact"},
	"lines": {"", "min max exact"}, "sentences": {"", "min max exact"},
	"contains": {"all", ""}, "not_contains": {"any", ""}, "starts_with": {"text", ""}, "ends_with": {"text", ""},
	"lowercase": {}, "uppercase": {}, "no_markdown": {}, "no_char": {"char", ""}, "language": {"lang", ""},
	"regex": {"pattern", "min max"}, "json": {"required_keys", ""},
}

// causes gives, for the types whose wrong answers can fail in several ways, what the scorer writes for each cause. The kinds
// of rules are causes too, and so are the paths of a JSON answer: see causePattern.
var causes = map[string]map[string]string{
	"regex":       {"missing": `^missing=\[[^\]]`, "forbidden": `forbidden_found=\[[^\]]`, "any": `any_ok=False`},
	"json":        {},
	"constraints": {},
	"summary":     {"fact": `missing fact `, "forbidden": `forbidden '`, "numbers": `numbers not in the source`, "max_words": ` words > `},
	"tools": {"missing": `missing \w+\(`, "order": `calls in the wrong order`, "forbidden": `forbidden tools called`,
		"max_calls": ` calls > `, "final": `final answer: |final: |no tool call, but `, "called": `called \[`,
		"no_question": `did not ask the user`},
}

// pattern is a regular expression to try with Python, whose syntax differs from the one of Go.
type pattern struct {
	Pattern string `json:"pattern"`
	Flags   string `json:"flags"` // "s": the dot takes line breaks; "m": ^ and $ stop at each line
	where   string
}

// reviewer gathers the faults of one question.
type reviewer struct {
	q        Question
	faults   []string
	patterns []pattern
}

func (r *reviewer) add(format string, args ...any) {
	if text := fmt.Sprintf(format, args...); !slices.Contains(r.faults, text) {
		r.faults = append(r.faults, text)
	}
}

func (r *reviewer) pattern(where, text, flags string) {
	r.patterns = append(r.patterns, pattern{text, flags, where})
}

func (r *reviewer) review(set settings) {
	q := r.q
	if !slices.Contains([]string{"easy", "medium", "hard"}, q.Level) {
		r.add("level is easy, medium or hard, not %q", q.Level)
	}
	if strings.TrimSpace(q.Skill) == "" {
		r.add("no skill")
	}
	for _, lang := range []string{"fr", "en"} {
		r.reviewText(lang, set.Canary)
	}

	fr, en := checkType(q.FR.Check), checkType(q.EN.Check)
	if fr != en {
		r.add("the check is of type %s in French and %s in English", fr, en)
	} else if fr == "number" || fr == "choice" {
		if differ := answer(q.FR) != answer(q.EN); differ && q.answerDiffers == "" {
			r.add("the answers of the two languages differ: say why in answer_differs")
		} else if !differ && q.answerDiffers != "" {
			r.add("answer_differs is set, but the answers are the same")
		}
	} else if q.answerDiffers != "" {
		r.add("answer_differs is for the types number and choice")
	}
	if want := familyType[q.Family]; want != "" && fr != want {
		r.add("a question of the family %s has a check of type %s", q.Family, want)
	}
	if fr != "tools" && q.maxSteps != defaultMaxSteps {
		r.add("max_steps is for the type tools")
	}
	if q.Family == "long_context" && q.Document == "" {
		r.add("a question of the family long_context needs a document")
	}
	if q.Family == "conversation" && (len(q.FR.Messages) == 0 || len(q.EN.Messages) == 0) {
		r.add("a question of the family conversation needs earlier messages")
	}
	if len(q.FR.Messages) != len(q.EN.Messages) {
		r.add("the two languages do not have the same number of messages")
	}
	// The mistake is easy to make with two texts side by side. The other languages may be the subject of multilingual.
	if q.Family != "multilingual" {
		if french, english := count(q.FR.Prompt, frenchWords), count(q.FR.Prompt, englishWords); english > french {
			r.add("the French prompt looks English")
		}
		if french, english := count(q.EN.Prompt, frenchWords), count(q.EN.Prompt, englishWords); french > english {
			r.add("the English prompt looks French")
		}
	}
}

func answer(t Text) string {
	var c checkSpec
	json.Unmarshal(t.Check, &c)
	return string(c.Answer)
}

var (
	frenchWords  = strings.Fields("le la les des une est et dans pour avec que qui sur pas du au ce cette par sont")
	englishWords = strings.Fields("the and is are to of for with that this in it you from by at be was has have")
)

func count(text string, words []string) int {
	n := 0
	for _, w := range strings.FieldsFunc(strings.ToLower(text), func(r rune) bool { return !unicode.IsLetter(r) }) {
		if slices.Contains(words, w) {
			n++
		}
	}
	return n
}

func (r *reviewer) reviewText(lang, canary string) {
	t := r.q.text(lang)
	add := func(format string, args ...any) { r.add(lang+": "+format, args...) }

	if strings.TrimSpace(t.Title) == "" {
		add("no title")
	}
	if t.Prompt == "" {
		add("no prompt")
	}
	shown := t.System + "\n" + t.Source + "\n" + t.Prompt
	for i, m := range t.Messages {
		shown += "\n" + m.Content
		if want := []string{"user", "assistant"}[i%2]; m.Role != want {
			add("message %d must be of the role %s", i+1, want)
		}
		if m.Content == "" {
			add("message %d is empty", i+1)
		}
	}
	if len(t.Messages)%2 == 1 {
		add("the earlier messages must end with the assistant: the next one is the prompt")
	}
	if strings.Contains(shown, canary) || strings.Contains(shown, "canary GUID") {
		add("the canary must not be shown to a model")
	}
	if strings.Contains(shown, "ANSWER:") {
		add("remove ANSWER: from the text, the program adds the line")
	}
	if r.q.Document != "" {
		if n := len([]rune(t.Source)); n < minDocument || n > maxDocument {
			add("the document has %d characters, not %d to %d", n, minDocument, maxDocument)
		}
		if t.System != "" {
			add("no system with a document: the engine reads the document once for all its questions only when it comes first")
		}
	}
	r.reviewCheck(lang, t, add)
	r.reviewAnswers(lang, t, add)
}

// reviewKeys checks the names of the fields of a check or of a rule.
func reviewKeys(raw json.RawMessage, allowed keys, label string) (faults []string) {
	var fields map[string]json.RawMessage
	json.Unmarshal(raw, &fields)
	must, may := strings.Fields(allowed.must), strings.Fields(allowed.may)
	for _, k := range must {
		if _, ok := fields[k]; !ok {
			faults = append(faults, fmt.Sprintf("%s needs %s", label, k))
		}
	}
	for _, k := range slices.Sorted(maps.Keys(fields)) {
		if k != "type" && k != "kind" && !slices.Contains(must, k) && !slices.Contains(may, k) {
			faults = append(faults, fmt.Sprintf("%s has no field %s", label, k))
		}
	}
	return faults
}

func (r *reviewer) reviewCheck(lang string, t Text, add func(string, ...any)) {
	var c checkSpec
	if err := strict(t.Check, &c); err != nil {
		add("check: %v", err)
		return
	}
	var expect string
	kind := c.Type
	if c.Type == "tools" {
		json.Unmarshal(c.Expect, &expect)
		kind += "/" + expect
	}
	allowed, ok := checkKeys[kind]
	if !ok {
		add("unknown check %q", kind)
		return
	}
	faults := reviewKeys(t.Check, allowed, "the check "+kind)
	for _, f := range faults {
		add("%s", f)
	}
	if len(faults) > 0 {
		return
	}
	if (len(t.Tools) > 0 || len(t.Results) > 0) && c.Type != "tools" {
		add("tools and results are for the type tools")
	}

	switch c.Type {
	case "number":
		var n float64
		if err := json.Unmarshal(c.Answer, &n); err != nil {
			add("answer is not a number")
		} else if math.Abs(n*100-math.Round(n*100)) > 1e-6 {
			add("the answer %v has more than two decimals: \"3,125\" is read as 3125", n)
		}
	case "choice":
		var letter string
		json.Unmarshal(c.Answer, &letter)
		options := optionLine.FindAllStringSubmatch(t.Prompt, -1)
		found := false
		for i, o := range options {
			if o[1] != string(rune('A'+i)) {
				add("the options must be A) B) C) ... in this order, one per line")
				break
			}
			found = found || o[1] == letter
		}
		if len(options) < minOptions {
			add("%d options, at least %d are needed, one per line: A) ...", len(options), minOptions)
		} else if !found {
			add("the answer %q is not one of the options", letter)
		}
	case "text":
		if len(c.Accept) == 0 {
			add("accept is empty")
		}
		if c.Mode != "" && c.Mode != "exact" && c.Mode != "contains" {
			add("mode is exact or contains, not %q", c.Mode)
		}
		readable(add, "accept", c.Accept)
	case "regex":
		if len(c.All)+len(c.Any) == 0 {
			add("the check needs all or any: with none alone, an answer about nothing passes")
		}
		r.addPatterns(lang+": all", c.All)
		r.addPatterns(lang+": any", c.Any)
		r.addPatterns(lang+": none", c.None)
	case "json":
		var v any
		json.Unmarshal(c.Expect, &v)
		if _, isMap := v.(map[string]any); !isMap {
			if _, isList := v.([]any); !isList {
				add("expect is an object or a list")
			}
		}
		r.reviewExpected(lang+": expect", v)
	case "python":
		if n := len(assertion.FindAllString(c.Tests, -1)); n < minAsserts {
			add("%d assert in the tests, at least %d are needed", n, minAsserts)
		}
		if c.Timeout < 0 || c.Timeout > maxPythonTime {
			add("timeout is %d s at most", maxPythonTime)
		}
		if m := missing.FindString(c.Tests + "\n" + t.Reference); m != "" {
			add("%s does not work in the sandbox", m)
		}
		named := false
		for _, m := range definition.FindAllStringSubmatch(t.Reference, -1) {
			if word(m[1]).MatchString(c.Tests) {
				named = true
				if !word(m[1]).MatchString(t.Prompt) {
					add("the tests use %s, which the prompt does not name", m[1])
				}
			}
		}
		if !named {
			add("the tests use no function or class of the reference")
		}
	case "sql":
		for _, m := range tableName.FindAllStringSubmatch(c.Setup, -1) {
			if !word(m[1]).MatchString(t.Prompt) {
				add("the prompt does not describe the table %s", m[1])
			}
		}
		if _, err := tieQuery(c.Reference); c.Ordered && err != nil {
			add("%v", err)
		}
	case "constraints":
		if len(c.Rules) == 0 {
			add("rules is empty")
		}
		r.reviewRules(lang, t, c.Rules, add)
	case "summary":
		if t.Source == "" {
			add("a summary needs a source or a document")
		}
		if len(c.Facts) == 0 {
			add("facts is empty")
		}
		for _, raw := range c.Facts {
			var alternatives []string
			if json.Unmarshal(raw, &alternatives) != nil {
				var one string
				if json.Unmarshal(raw, &one) != nil {
					add("a fact is a pattern or a list of patterns")
				}
				alternatives = []string{one}
			}
			if len(alternatives) == 0 {
				add("a fact has no pattern")
			}
			r.addPatterns(lang+": facts", alternatives)
		}
		r.addPatterns(lang+": forbidden", c.Forbidden)
		if !announced(t.asked(), c.MaxWords, wordUnit) {
			add("the prompt does not announce the limit of %d words", c.MaxWords)
		}
		r.reviewRules(lang, t, c.Rules, add)
	case "tools":
		r.reviewTools(lang, t, c, add)
	}
}

var (
	optionLine = regexp.MustCompile(`(?m)^([A-Z])\) \S`)
	assertion  = regexp.MustCompile(`(?m)^\s*assert\b`)
	definition = regexp.MustCompile(`(?m)^(?:def|class)\s+(\w+)`)
	missing    = regexp.MustCompile(`\b(?:threading|multiprocessing|subprocess|socket|asyncio|concurrent|time\.sleep|input\()`)
	tableName  = regexp.MustCompile(`(?i)\bcreate\s+table\s+(\w+)`)
	readableRE = regexp.MustCompile(`[0-9A-Za-zÀ-ÿ]`)
)

func word(name string) *regexp.Regexp {
	return regexp.MustCompile(`\b` + regexp.QuoteMeta(name) + `\b`)
}

// readable refuses a text that the scorer reduces to nothing, and then finds in any answer.
func readable(add func(string, ...any), where string, texts []string) {
	for _, s := range texts {
		if !readableRE.MatchString(s) {
			add("%s: %q has no letter or digit", where, s)
		}
	}
}

func (r *reviewer) addPatterns(where string, list []string) {
	for _, p := range list {
		r.pattern(where, p, "s")
	}
}

// reviewExpected walks through the expected value of a JSON answer or of the arguments of a call.
func (r *reviewer) reviewExpected(where string, v any) {
	switch v := v.(type) {
	case []any:
		for _, x := range v {
			r.reviewExpected(where, x)
		}
	case map[string]any:
		special := ""
		for k := range v {
			if strings.HasPrefix(k, "$") {
				special = k
			}
		}
		if special == "" {
			for _, k := range slices.Sorted(maps.Keys(v)) {
				r.reviewExpected(where+"."+k, v[k])
			}
			return
		}
		if _, tol := v["tol"]; len(v) > 1 && !(special == "$approx" && tol && len(v) == 2) {
			r.add("%s: %s stands alone, or with tol for $approx", where, special)
		}
		switch x := v[special]; special {
		case "$any", "$ordered", "$unordered":
			list, ok := x.([]any)
			if !ok || len(list) == 0 {
				r.add("%s: %s needs a list", where, special)
			}
			r.reviewExpected(where, list)
		case "$approx":
			if _, ok := x.(float64); !ok {
				r.add("%s: $approx needs a number", where)
			}
		case "$regex":
			text, ok := x.(string)
			if !ok {
				r.add("%s: $regex needs a pattern", where)
			}
			r.pattern(where, text, "")
		case "$null":
			if x != true {
				r.add("%s: write { \"$null\" = true }", where)
			}
		default:
			r.add("%s: unknown %s", where, special)
		}
	}
}

func (r *reviewer) reviewRules(lang string, t Text, rules []json.RawMessage, add func(string, ...any)) {
	for _, raw := range rules {
		var k ruleSpec
		if err := strict(raw, &k); err != nil {
			add("rule: %v", err)
			continue
		}
		allowed, ok := ruleKeys[k.Kind]
		if !ok {
			add("unknown rule %q", k.Kind)
			continue
		}
		faults := reviewKeys(raw, allowed, "the rule "+k.Kind)
		for _, f := range faults {
			add("%s", f)
		}
		if len(faults) > 0 {
			continue
		}
		readable(add, "the rule "+k.Kind, slices.Concat(k.All, k.Any))

		switch k.Kind {
		case "word_count", "char_count", "bullets", "numbered", "paragraphs", "lines", "sentences":
			unit := map[string]*regexp.Regexp{"word_count": wordUnit, "char_count": charUnit}[k.Kind]
			bounds := 0
			for _, n := range []*int{k.Min, k.Max, k.Exact} {
				if n == nil {
					continue
				}
				bounds++
				if !announced(t.asked(), *n, unit) {
					add("the prompt does not announce the %d of the rule %s", *n, k.Kind)
				}
			}
			if bounds == 0 || k.Exact != nil && bounds > 1 {
				add("the rule %s needs exact, or min and max or one of them", k.Kind)
			}
		case "contains", "not_contains":
			if len(k.All)+len(k.Any) == 0 {
				add("the rule %s has no word", k.Kind)
			}
		case "starts_with", "ends_with":
			readable(add, "the rule "+k.Kind, []string{k.Text})
		case "no_char":
			if k.Char == "" {
				add("the rule no_char needs a character")
			}
		case "language":
			if !slices.Contains([]string{"en", "fr", "es", "de", "it"}, k.Lang) {
				add("the rule language knows en, fr, es, de and it, not %q", k.Lang)
			}
			for _, text := range append([]string{t.Reference}, t.Good...) {
				if n := len(strings.Fields(text)); n < minLangWords {
					add("the rule language misjudges short texts: ask for at least %d words (an accepted answer has %d)", minLangWords, n)
				}
			}
		case "regex":
			r.pattern(lang+": rule regex", k.Pattern, "m")
		}
	}
}

// asked is what the user writes, without the text to read.
func (t Text) asked() string {
	out := t.System + "\n" + t.Prompt
	for _, m := range t.Messages {
		out += "\n" + m.Content
	}
	return out
}

var (
	wordUnit = regexp.MustCompile(`(?i)^[^.!?\n]*?\b(?:words?|mots?)\b`)
	charUnit = regexp.MustCompile(`(?i)^[^.!?\n]*?(?:characters?|caractères?)`)
	spelled  = map[int]string{1: "one|a|an|un|une", 2: "two|deux", 3: "three|trois", 4: "four|quatre", 5: "five|cinq", 6: "six",
		7: "seven|sept", 8: "eight|huit", 9: "nine|neuf", 10: "ten|dix", 11: "eleven|onze", 12: "twelve|douze"}
)

// announced tells whether the text gives the number n, in digits or in letters, followed by its unit when there is one.
func announced(text string, n int, unit *regexp.Regexp) bool {
	number := strconv.Itoa(n)
	if s := spelled[n]; s != "" {
		number += "|" + s
	}
	for _, at := range regexp.MustCompile(`(?i)(?:^|[^\pL\pN])(?:`+number+`)(?:$|[^\pL\pN])`).FindAllStringIndex(text, -1) {
		rest := text[max(0, at[1]-1):]
		if unit == nil {
			return true
		}
		if m := unit.FindString(rest); m != "" && len([]rune(m)) <= announcedWithin {
			return true
		}
	}
	return false
}

func (r *reviewer) reviewTools(lang string, t Text, c checkSpec, add func(string, ...any)) {
	if len(t.Tools) == 0 {
		add("no tools")
	}
	known := map[string]Tool{}
	for _, tool := range t.Tools {
		if _, twice := known[tool.Name]; twice {
			add("the tool %s is there twice", tool.Name)
		}
		known[tool.Name] = tool
		if tool.Description == "" {
			add("the tool %s has no description", tool.Name)
		}
		for _, name := range slices.Sorted(maps.Keys(tool.Properties)) {
			p, _ := tool.Properties[name].(map[string]any)
			if kind, _ := p["type"].(string); !slices.Contains([]string{"string", "integer", "number", "boolean", "array", "object"}, kind) {
				add("%s.%s: unknown type %q", tool.Name, name, kind)
			}
			if s, _ := p["description"].(string); s == "" {
				add("%s.%s has no description", tool.Name, name)
			}
		}
		for _, name := range tool.Required {
			if tool.Properties[name] == nil {
				add("%s requires %s, which is not one of its properties", tool.Name, name)
			}
		}
	}
	for _, name := range slices.Concat(c.Forbidden, c.FreeCalls, c.AllowedBeforeAsk) {
		if _, ok := known[name]; !ok {
			add("the check names an unknown tool, %s", name)
		}
	}
	for _, result := range t.Results {
		tool, ok := known[result.Name]
		if !ok {
			add("results: unknown tool %s", result.Name)
			continue
		}
		if result.Result == "" {
			add("results: %s gives an empty text", result.Name)
		}
		for _, name := range slices.Sorted(maps.Keys(result.When)) {
			if tool.Properties[name] == nil {
				add("results: %s has no argument %s", result.Name, name)
			}
			switch result.When[name].(type) {
			case string, float64, bool:
			default:
				add("results: when holds plain values only (%s)", name)
			}
		}
	}
	if len(c.Calls) == 0 && string(c.Expect) == `"call"` {
		add("calls is empty")
	}
	for _, call := range c.Calls {
		tool, ok := known[call.Name]
		if !ok {
			add("calls: unknown tool %s", call.Name)
			continue
		}
		for _, name := range slices.Sorted(maps.Keys(call.Args)) {
			if tool.Properties[name] == nil {
				add("calls: %s has no argument %s", call.Name, name)
			}
			r.reviewExpected(lang+": calls."+call.Name+"."+name, call.Args[name])
		}
	}
	r.addPatterns(lang+": final_regex", c.FinalRegex)
	r.addPatterns(lang+": final_none", c.FinalNone)

	for i, turns := range append([][]Turn{t.ReferenceTurns}, t.GoodTurns...) {
		label := "reference_turns"
		if i > 0 {
			label = fmt.Sprintf("good_turns %d", i)
		}
		reviewTurns(turns, label, r.q.maxSteps, known, add)
	}
	for i, w := range t.Wrong {
		reviewTurns(w.Turns, fmt.Sprintf("wrong %d", i+1), r.q.maxSteps, nil, add)
	}
}

// reviewTurns checks that the turns are a conversation that can happen. The calls are compared with the tools when tools is
// not nil: a wrong answer may misuse them.
func reviewTurns(turns []Turn, label string, maxSteps int, tools map[string]Tool, add func(string, ...any)) {
	if len(turns) > maxSteps {
		add("%s has %d turns, more than max_steps (%d)", label, len(turns), maxSteps)
	}
	for i, turn := range turns {
		if last := i == len(turns)-1; last && (len(turn.Calls) > 0 || strings.TrimSpace(turn.Content) == "") {
			add("%s must end with a turn that has a content and no call", label)
		} else if !last && len(turn.Calls) == 0 {
			add("%s: turn %d has no call, so it is the last one", label, i+1)
		}
		for _, call := range turn.Calls {
			if tools == nil {
				continue
			}
			tool, ok := tools[call.Name]
			if !ok {
				add("%s: unknown tool %s", label, call.Name)
			}
			for _, name := range slices.Sorted(maps.Keys(call.Args)) {
				if ok && tool.Properties[name] == nil {
					add("%s: %s has no argument %s", label, call.Name, name)
				}
			}
			for _, name := range tool.Required {
				if _, given := call.Args[name]; !given {
					add("%s: %s without its argument %s", label, call.Name, name)
				}
			}
		}
	}
}

var answerLine = regexp.MustCompile(`(?:^|\n)ANSWER: \S[^\n]*$`)

func (r *reviewer) reviewAnswers(lang string, t Text, add func(string, ...any)) {
	kind := checkType(t.Check)
	if kind == "tools" {
		if t.Reference != "" || len(t.Good) > 0 {
			add("the type tools has reference_turns and good_turns")
		}
		if len(t.ReferenceTurns) == 0 {
			add("no reference_turns")
		}
	} else {
		if len(t.ReferenceTurns)+len(t.GoodTurns) > 0 {
			add("reference_turns and good_turns are for the type tools")
		}
		if strings.TrimSpace(t.Reference) == "" {
			add("no reference")
		}
	}
	var ask struct{ Expect any }
	json.Unmarshal(t.Check, &ask)
	if needsGood := kind == "regex" || kind == "constraints" || kind == "summary" || kind == "tools" && ask.Expect == "ask"; needsGood &&
		len(t.Good)+len(t.GoodTurns) == 0 {
		add("this type of check needs another good answer, in good or good_turns")
	}
	if len(t.Wrong) < minWrong {
		add("%d wrong answers, at least %d are needed", len(t.Wrong), minWrong)
	}
	hasLine := kind == "number" || kind == "choice" || kind == "text"
	if hasLine && !answerLine.MatchString(strings.TrimSpace(t.Reference)) {
		add("the last line of the reference must be ANSWER: ...")
	}
	for i, w := range t.Wrong {
		label := fmt.Sprintf("wrong %d", i+1)
		if kind == "tools" && (w.Answer != "" || len(w.Turns) == 0) {
			add("%s: the type tools has turns", label)
		} else if kind != "tools" && (len(w.Turns) > 0 || strings.TrimSpace(w.Answer) == "") {
			add("%s has no answer", label)
		}
		if hasLine && !answerLine.MatchString(strings.TrimSpace(w.Answer)) {
			add("%s: its last line must be ANSWER: ...", label)
		}
		if w.Answer != "" && w.Answer == t.Reference {
			add("%s is the reference", label)
		}
		for j, other := range t.Wrong[:i] {
			if reflect.DeepEqual(w, other) {
				add("%s is the same as wrong %d", label, j+1)
			}
		}
		if causes[kind] == nil {
			if w.Cause != "" {
				add("%s: the type %s has no cause to give", label, kind)
			}
		} else if _, ok := causePattern(kind, w.Cause); !ok {
			add("%s: unknown cause %q", label, w.Cause)
		}
	}
}

// causePattern is what the detail of the score must match when an answer fails for this cause.
func causePattern(kind, cause string) (*regexp.Regexp, bool) {
	if text, ok := causes[kind][cause]; ok {
		return regexp.MustCompile(text), true
	}
	_, rule := ruleKeys[cause]
	if kind == "json" && strings.HasPrefix(cause, ".") || (kind == "constraints" || kind == "summary") && rule {
		return regexp.MustCompile(`(?:^|; )` + regexp.QuoteMeta(cause) + `: `), true
	}
	return nil, false
}

var limitClause = regexp.MustCompile(`(?is)\blimit\b.*$`)
var direction = regexp.MustCompile(`(?is)\s+(?:asc|desc|nulls\s+(?:first|last))\b`)

// tieQuery gives a query that returns a row when two rows of the reference have the same place in its order: another right
// answer could then put them the other way.
func tieQuery(reference string) (string, error) {
	noOrder := fmt.Errorf("the reference needs an ORDER BY on its columns, the last thing before a LIMIT")
	lower := strings.ToLower(reference)
	at := strings.LastIndex(lower, "order by")
	if at < 0 {
		return "", noOrder
	}
	terms := strings.TrimRight(strings.TrimSpace(reference[at+len("order by"):]), "; \n")
	depth := 0
	for _, r := range terms {
		switch r {
		case '(':
			depth++
		case ')':
			depth--
		}
		if depth < 0 {
			return "", noOrder // inside a subquery or a window
		}
	}
	terms = direction.ReplaceAllString(limitClause.ReplaceAllString(terms, ""), "")
	return "SELECT *, count(*) FROM (" + reference[:at] + ") GROUP BY " + terms + " HAVING count(*) > 1", nil
}
