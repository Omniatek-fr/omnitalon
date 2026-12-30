package chat

import (
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
)

// The comparisons follow norm, parse_number and match_value of internal/scoring/py/scoring.py: a planned result and the
// score must accept the same arguments.

// plain gives the letters that an accented one stands for.
var plain = func() map[rune]string {
	m := map[rune]string{'ﬁ': "fi", 'ﬂ': "fl", '\u00a0': " ", '\u202f': " "}
	for base, letters := range map[string]string{
		"a": "àáâãäåāăą", "c": "çćĉċč", "d": "ď", "e": "èéêëēĕėęě", "g": "ĝğġģ", "h": "ĥ", "i": "ìíîïĩīĭį", "j": "ĵ",
		"k": "ķ", "l": "ĺļľ", "n": "ñńņň", "o": "òóôõöōŏő", "r": "ŕŗř", "s": "śŝşš", "t": "ţť", "u": "ùúûüũūŭůűų",
		"w": "ŵ", "y": "ýÿŷ", "z": "źżž"} {
		for _, r := range letters {
			m[r] = base
		}
	}
	return m
}()

var (
	notWord    = regexp.MustCompile(`[^a-z0-9_\s@.+-]`)
	spaces     = regexp.MustCompile(`\s+`)
	number     = regexp.MustCompile(`-?\d[\d\s\x{00a0}\x{202f}',.]*\d|-?\d`)
	numberJunk = regexp.MustCompile(`[\s\x{00a0}\x{202f}']`)
)

// Norm gives a text in lower case, without accents, with spaces for punctuation.
func Norm(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if base, ok := plain[r]; ok {
			b.WriteString(base)
		} else if r < 128 {
			b.WriteRune(r)
		}
	}
	return strings.Trim(spaces.ReplaceAllString(notWord.ReplaceAllString(b.String(), " "), " "), " .")
}

func text(v any) string {
	switch x := v.(type) {
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case []any, map[string]any:
		data, _ := json.Marshal(x)
		return string(data)
	}
	return fmt.Sprint(v)
}

func asNumber(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case int:
		return float64(x), true
	case int64:
		return float64(x), true
	case json.Number:
		f, err := x.Float64()
		return f, err == nil
	}
	return 0, false
}

// parseNumber reads the first number of a text, written the French or the English way: "1 234,50", "1,234.50".
func parseNumber(s string) (float64, bool) {
	t := strings.TrimRight(numberJunk.ReplaceAllString(number.FindString(strings.ReplaceAll(s, "−", "-")), ""), ".,")
	comma, dot := strings.LastIndex(t, ","), strings.LastIndex(t, ".")
	switch {
	case comma >= 0 && dot >= 0 && comma > dot:
		t = strings.ReplaceAll(strings.ReplaceAll(t, ".", ""), ",", ".")
	case comma >= 0 && dot < 0 && strings.Count(t, ",") == 1 && len(t)-comma-1 != 3:
		t = strings.ReplaceAll(t, ",", ".")
	case comma >= 0:
		t = strings.ReplaceAll(t, ",", "")
	case strings.Count(t, ".") > 1:
		t = strings.ReplaceAll(t, ".", "")
	}
	f, err := strconv.ParseFloat(t, 64)
	return f, err == nil
}

func key(k string) string { return strings.ReplaceAll(Norm(k), " ", "_") }

// MatchWhen tells whether the arguments of a tool call hold every value of when.
func MatchWhen(args, when map[string]any) bool {
	for name, want := range when {
		got, ok := args[name]
		if !ok {
			for other, v := range args {
				if key(other) == key(name) {
					got = v
				}
			}
		}
		if got == nil || !same(got, want) {
			return false
		}
	}
	return true
}

func same(got, want any) bool {
	if w, ok := want.(bool); ok {
		g, ok := got.(bool)
		if !ok {
			said := strings.ToLower(text(got))
			g = said == "true" || said == "yes" || said == "oui"
		}
		return g == w
	}
	if w, ok := asNumber(want); ok {
		g, ok := asNumber(got)
		if !ok {
			g, ok = parseNumber(text(got))
		}
		return ok && math.Abs(g-w) <= 0.011
	}
	return Norm(text(got)) == Norm(text(want))
}
