// Package words writes in the terminal with the sentences of the interface. It is the Go side of web/src/i18n.ts.
package words

import (
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/Omniatek-fr/omnitalon/internal/fault"
	"github.com/Omniatek-fr/omnitalon/web/src/i18n"
)

// Params are the values of a sentence, by name.
type Params map[string]any

// Words are the sentences of a language.
type Words struct {
	french bool
	mac    bool // the sentences "mac.<key>" take the place of the others, and PC becomes Mac
	texts  map[string]string
}

// In gives the sentences in French, or in English for any other language.
func In(lang string) *Words {
	w, file := &Words{french: lang == "fr"}, i18n.EN
	if w.french {
		file = i18n.FR
	}
	if err := json.Unmarshal(file, &w.texts); err != nil {
		panic(err) // the file is in the program
	}
	return w
}

// OnMac gives the same words for a Mac.
func (w *Words) OnMac() *Words { return &Words{french: w.french, mac: true, texts: w.texts} }

var pc = regexp.MustCompile(`\bPC(s?)\b`)

var hole = regexp.MustCompile(`\{\w+\}`)

// T writes the sentence of a key. A value that is missing leaves its name between braces.
func (w *Words) T(key string, p Params) string {
	text, ok := w.texts[key]
	if !ok {
		return key
	}
	if own, ok := w.texts["mac."+key]; w.mac && ok {
		text = own
	} else if w.mac {
		text = pc.ReplaceAllString(text, "Mac$1")
	}
	text = hole.ReplaceAllStringFunc(text, func(name string) string {
		switch v := p[name[1:len(name)-1]].(type) {
		case nil:
			return name
		case int:
			return w.Num(float64(v), 0)
		case float64:
			return w.Num(v, 0)
		default:
			return fmt.Sprint(v)
		}
	})
	return strings.ReplaceAll(text, "\u00a0", " ") // some terminals show it as a letter
}

func (w *Words) has(key string) bool { _, ok := w.texts[key]; return ok }

// Fault writes the sentence of a fault: the one that needs its values, the one of its reason, or the plain one.
func (w *Words) Fault(f *fault.Fault) string {
	p := Params{}
	for name, v := range f.Params {
		names, list := v.([]string)
		if raw, ok := v.([]any); ok { // read back from the store
			list = true
			for _, x := range raw {
				names = append(names, fmt.Sprint(x))
			}
		}
		base, size := strings.CutSuffix(name, "_mib")
		switch {
		case list && len(names) == 0:
			p[name] = w.T("pc.programs.others", nil)
		case list:
			names = slices.Clone(names)
			for i := range names {
				names[i] = strings.TrimSuffix(names[i], ".exe")
			}
			p[name] = w.List(names)
		case size:
			if n, err := strconv.ParseFloat(fmt.Sprint(v), 64); err == nil && n >= 0 {
				p[base] = w.Size(int(n))
			}
		default:
			p[name] = v
		}
	}
	key := "fault." + f.Code
	if w.has(key + ".with") {
		if text := w.T(key+".with", p); !strings.Contains(text, "{") {
			return text
		}
	}
	for _, name := range []string{"why", "reason"} {
		if why := key + "." + fmt.Sprint(f.Params[name]); w.has(why) {
			return w.T(why, p)
		}
	}
	if w.has(key) {
		return w.T(key, p)
	}
	return w.T("fault.internal", nil)
}

// Num writes a number with at most so many decimals.
func (w *Words) Num(x float64, digits int) string {
	text := strconv.FormatFloat(x, 'f', digits, 64)
	if digits > 0 {
		text = strings.TrimRight(strings.TrimRight(text, "0"), ".")
	}
	whole, part, _ := strings.Cut(text, ".")
	group, mark := ",", "."
	if w.french {
		group, mark = " ", ","
	}
	for i := len(whole) - 3; i > 0 && whole[i-1] != '-'; i -= 3 {
		whole = whole[:i] + group + whole[i:]
	}
	if part != "" {
		return whole + mark + part
	}
	return whole
}

// Size writes a size as Windows shows it.
func (w *Words) Size(mib int) string {
	mega, giga := " MB", " GB"
	if w.french {
		mega, giga = " Mo", " Go"
	}
	if mib < 1000 {
		return strconv.Itoa(mib) + mega
	}
	return w.Num(float64(mib)/1024, 1) + giga
}

// Pct writes a share of 1.
func (w *Words) Pct(x float64) string {
	if w.french {
		return w.Num(100*x, 0) + " %"
	}
	return w.Num(100*x, 0) + "%"
}

// Dur writes an estimate: to the second under a minute, to the nearest five minutes above ten.
func (w *Words) Dur(seconds float64) string {
	sec, hour := " sec", " hr"
	if w.french {
		sec, hour = " s", " h"
	}
	if seconds < 60 {
		if seconds < 20 {
			return w.Num(seconds, 1) + sec
		}
		return w.Num(seconds, 0) + sec
	}
	min := int(math.Round(seconds / 60))
	if min >= 10 {
		min = (min + 2) / 5 * 5
	}
	switch {
	case min < 60:
		return strconv.Itoa(min) + " min"
	case min%60 == 0:
		return strconv.Itoa(min/60) + hour
	}
	return strconv.Itoa(min/60) + hour + " " + strconv.Itoa(min%60) + " min"
}

// List writes "a, b and c".
func (w *Words) List(names []string) string {
	and := " and "
	if w.french {
		and = " et "
	}
	if len(names) < 2 {
		return strings.Join(names, "")
	}
	last := len(names) - 1
	if !w.french && last > 1 {
		and = "," + and
	}
	return strings.Join(names[:last], ", ") + and + names[last]
}

// Settings writes the names of some engine settings. One that this list does not know is shown as it is.
func (w *Words) Settings(list []string) string {
	if len(list) == 0 {
		return w.T("set.none", nil)
	}
	var out []string
	for _, name := range list {
		kind, value, _ := strings.Cut(name, "/")
		x := Params{"x": strings.TrimLeft(value, "gpu")}
		switch {
		case name == "experts/all":
			name = w.T("set.experts.all", nil)
		case kind == "ub", kind == "placement", kind == "experts", kind == "threads":
			name = w.T("set."+kind, x)
		case kind == "cache":
			name = w.T("set.cache", nil)
		case kind == "spec" && w.has("set."+value):
			name = w.T("set."+value, nil)
		}
		out = append(out, name)
	}
	return strings.Join(out, " + ")
}
