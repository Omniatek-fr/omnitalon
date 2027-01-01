package share

import (
	"cmp"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/Omniatek-fr/omnitalon/internal/api"
	"github.com/Omniatek-fr/omnitalon/internal/fault"
	"github.com/Omniatek-fr/omnitalon/internal/hardware"
)

// Text is what the user sees and may send: the text, and the address of a prefilled form that holds it.
type Text struct {
	Text string `json:"text"`
	URL  string `json:"url"`
}

// Failure is what a problem leaves: where it happened and what it said.
type Failure struct {
	Program string // version of Omnitalon
	Machine hardware.Machine
	Engine  string // "llama.cpp b12977"
	Bank    string
	Need    api.Need
	Model   string
	Variant string
	Fault   fault.Fault
	Command []string // the line that was started, when there is one
	Log     []string // last lines of the engine's log
}

// words holds every label of a text, by language. Another language falls back on English.
var words = map[string]map[string]string{
	"en": {
		"card": "Omnitalon result", "problem": "Omnitalon problem", "need": "Need", "length": "Length", "priority": "Priority",
		"formula": "Formula", "lang": "Test language", "keep": "Left to the other programs", "ctx": "Context", "model": "Model", "engine": "Engine", "variant": "Variant",
		"where": "Placed on", "settings": "Settings", "default": "default", "measures": "Measures", "read": "Reading", "write": "Writing",
		"ttft": "First word", "time": "Typical exchange", "mem": "Memory used", "score": "Quality", "gain": "Gain over default",
		"machine": "Machine", "os": "System", "cpu": "Processor", "ram": "Memory", "cards": "Cards", "driver": "Driver", "bank": "Question bank",
		"program": "Program", "fault": "Fault", "values": "Values", "command": "Command", "log": "Engine log", "unknown": "unknown",
		"tps": "tokens/s", "s": "s", "mib": "MiB", "threads": "threads", "asked": "questions", "card.where": "card",
		"file": "Diagnostic file", "file.how": "more is in it. Save it from the settings of Omnitalon, or with \"omnitalon report\", and attach it here",
		"spill.where": "card and memory", "ram.where": "memory", "first": "%d of the %d first questions, a rough idea",
	},
	"fr": {
		"card": "Résultat Omnitalon", "problem": "Problème Omnitalon", "need": "Besoin", "length": "Longueur", "priority": "Priorité",
		"formula": "Formule", "lang": "Langue des tests", "keep": "Laissé aux autres programmes", "ctx": "Contexte", "model": "Modèle", "engine": "Moteur", "variant": "Variante",
		"where": "Placé sur", "settings": "Réglages", "default": "par défaut", "measures": "Mesures", "read": "Lecture", "write": "Écriture",
		"ttft": "Premier mot", "time": "Échange type", "mem": "Mémoire utilisée", "score": "Qualité", "gain": "Gain sur le réglage par défaut",
		"machine": "Machine", "os": "Système", "cpu": "Processeur", "ram": "Mémoire", "cards": "Cartes", "driver": "Pilote", "bank": "Banque de questions",
		"program": "Programme", "fault": "Panne", "values": "Valeurs", "command": "Commande", "log": "Journal du moteur", "unknown": "inconnu",
		"tps": "jetons/s", "s": "s", "mib": "Mio", "threads": "fils", "asked": "questions", "card.where": "la carte",
		"file": "Fichier de diagnostic", "file.how": "il en dit plus. Enregistre-le depuis les réglages d’Omnitalon, ou avec « omnitalon report », et joins-le ici",
		"spill.where": "la carte et la mémoire", "ram.where": "la mémoire", "first": "%d sur les %d premières questions, une idée approximative",
	},
}

type writer struct {
	b    strings.Builder
	w    map[string]string
	lang string
}

func newWriter(lang string) *writer {
	if _, ok := words[lang]; !ok {
		lang = "en"
	}
	return &writer{w: words[lang], lang: lang}
}

func (t *writer) t(k string) string { return t.w[k] }
func (t *writer) line(k, v string)  { fmt.Fprintf(&t.b, "%s: %s\n", t.w[k], v) }
func (t *writer) head(k string)     { fmt.Fprintf(&t.b, "\n[%s]\n", t.w[k]) }

// num writes a number with its language's decimal mark; a value that was not measured (-1 or less) is "unknown".
func (t *writer) num(v float64, digits int) string {
	if v < 0 {
		return t.w["unknown"]
	}
	s := strconv.FormatFloat(v, 'f', digits, 64)
	if t.lang == "fr" {
		s = strings.Replace(s, ".", ",", 1)
	}
	return s
}

func (t *writer) mib(v int) string {
	if v < 0 {
		return t.w["unknown"]
	}
	return fmt.Sprintf("%d %s", v, t.w["mib"])
}

func (t *writer) machine(m hardware.Machine) {
	t.head("machine")
	t.line("os", cmp.Or(m.OSVersion, m.OS))
	t.line("cpu", fmt.Sprintf("%s (%d %s)", m.CPU, m.Threads, t.t("threads")))
	t.line("ram", t.mib(m.RAMTotalMiB))
	for _, c := range m.Cards {
		t.line("cards", fmt.Sprintf("%s, %s, %s", c.Name, c.Vendor, t.mib(c.TotalMiB)))
	}
	if m.Driver != "" {
		t.line("driver", strings.TrimSpace(m.Driver+" CUDA "+m.CUDA))
	}
}

// Card writes the card of a result, masked. program is the version of Omnitalon.
func Card(lang string, a api.Answer, program string, m Masker) Text {
	t := newWriter(lang)
	t.b.WriteString("## " + t.t("card") + "\n")
	t.line("program", program)
	t.line("need", a.Need.Need)
	t.line("length", a.Need.Length)
	t.line("priority", a.Need.Priority)
	t.line("formula", a.Need.Formula)
	t.line("lang", a.Need.TestLang)
	if a.Need.Shared {
		t.line("keep", t.mib(a.Need.KeepMiB))
	}
	t.line("ctx", strconv.Itoa(a.Ctx))
	w := a.Winner
	t.head("model")
	t.line("model", strings.TrimSpace(w.Name+" "+w.Quant))
	t.line("engine", a.Engine)
	t.line("variant", w.Variant)
	t.line("where", t.t(w.Where+".where"))
	if len(w.Settings) == 0 {
		t.line("settings", t.t("default"))
	} else {
		t.line("settings", strings.Join(w.Settings, ", "))
	}
	t.head("measures")
	t.line("read", t.num(w.ReadTPS, 1)+" "+t.t("tps"))
	t.line("write", t.num(w.WriteTPS, 1)+" "+t.t("tps"))
	t.line("ttft", t.num(w.TTFTS, 1)+" "+t.t("s"))
	t.line("time", t.num(w.TimeS, 1)+" "+t.t("s"))
	t.line("mem", t.mib(w.UsedMiB))
	if w.Score >= 0 {
		t.line("score", fmt.Sprintf("%s %% (%s - %s), %d %s", t.num(w.Score*100, 0), t.num(w.Lo*100, 0), t.num(w.Hi*100, 0), w.Asked, t.t("asked")))
	} else if w.First != nil {
		t.line("score", fmt.Sprintf(t.t("first"), w.First.Right, w.First.Asked))
	} else {
		t.line("score", t.t("unknown"))
	}
	t.line("gain", t.num(a.GainPct, 1)+" %")
	t.machine(a.Machine)
	t.line("bank", a.Bank)
	return withURL("result.yml", "card", "[Result] "+m.Mask(w.Name), m.Mask(t.b.String()))
}

// Problem writes the report of a failure, masked.
func Problem(lang string, p Failure, m Masker) Text {
	t := newWriter(lang)
	t.b.WriteString("## " + t.t("problem") + "\n")
	t.line("file", t.t("file.how"))
	t.line("program", p.Program)
	t.line("fault", cmp.Or(p.Fault.Code, t.t("unknown")))
	if len(p.Fault.Params) > 0 {
		keys := make([]string, 0, len(p.Fault.Params))
		for k := range p.Fault.Params {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			v := p.Fault.Params[k]
			if names, ok := v.([]string); ok && k == "programs" { // what the user runs is their business
				names = slices.Clone(names)
				for i := range names {
					names[i] = hardware.PublicName(names[i])
				}
				v = names
			}
			t.line("values", fmt.Sprintf("%s = %s", k, flat(v)))
		}
	}
	if p.Fault.Cause != nil {
		t.line("values", "cause = "+flat(p.Fault.Cause.Error()))
	}
	t.line("need", p.Need.Need)
	t.line("model", p.Model)
	t.line("engine", p.Engine)
	t.line("variant", p.Variant)
	t.machine(p.Machine)
	t.line("bank", p.Bank)
	if len(p.Command) > 0 {
		t.head("command")
		t.b.WriteString(strings.Join(p.Command, " ") + "\n")
	}
	if len(p.Log) > 0 {
		t.head("log")
		t.b.WriteString(strings.Join(slices.Clone(p.Log), "\n") + "\n")
	}
	return withURL("problem.yml", "report", strings.TrimSpace("[Problem] "+p.Fault.Code), m.Mask(t.b.String()))
}

func flat(v any) string {
	switch x := v.(type) {
	case []string:
		return strings.Join(x, " | ")
	case string:
		return strings.Join(strings.Fields(x), " ")
	}
	return fmt.Sprint(v)
}
