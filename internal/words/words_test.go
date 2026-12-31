package words

import (
	"strings"
	"testing"

	"github.com/Omniatek-fr/omnitalon/internal/fault"
)

func TestFault(t *testing.T) {
	fr, en := In("fr"), In("en")
	busy := []any{"card", "X", "used_mib", 6302, "total_mib", 8192, "fits_mib", 5200.0} // a number read back from the store is a float64
	for _, c := range []struct {
		w    *Words
		f    *fault.Fault
		want string
	}{
		{fr, fault.New("trial.nobody", nil, "models", 1), "Aucun modèle n’a pu fonctionner sur ton PC."},
		{fr, fault.New("card.busy", nil, append(busy, "programs", []string{"ollama.exe", "game"})...), "6,2 Go sur 8 Go sont pris par ollama et game. Une fois libre, elle peut tenir des modèles jusqu’à environ 5,1 Go."},
		{en, fault.New("card.busy", nil, append(busy, "programs", []any{})...), "6.2 GB of 8 GB are held by other programs."},
		{fr, fault.New("card.busy", nil, "used_mib", -1), "D’autres programmes utilisent ta carte."},
		{fr, fault.New("quality.poor", nil, "right", 5, "asked", 12.0), "juste à 5 questions sur 12 seulement"},
		{en, fault.New("path.wrong", nil, "why", "network"), "on the network"},
		{en, fault.New("engine.new", nil), "unexpected problem"},
		{fr.OnMac(), fault.New("trial.nobody", nil), "sur ton Mac."},
		{en.OnMac(), fault.New("model.memory", nil), "than your Mac can give it"},
		{en, fault.New("engine.macos", nil, "found", "12.7", "need", "13.3"), "has macOS 12.7"},
	} {
		if got := c.w.Fault(c.f); !strings.Contains(got, c.want) || strings.Contains(got, "{") {
			t.Errorf("%s: %q, want %q", c.f.Code, got, c.want)
		}
	}
}

func TestValues(t *testing.T) {
	fr, en := In("fr"), In("en")
	for want, got := range map[string]string{
		"32 768": fr.Num(32768, 0), "1,234.5": en.Num(1234.5, 1), "9,4 s": fr.Dur(9.42), "1 h 5 min": fr.Dur(3900), "15 min": fr.Dur(840), "4 min": en.Dur(230),
		"10,2 Go": fr.Size(10445), "88 %": fr.Pct(0.88), "a, b, and c": en.List([]string{"a", "b", "c"}),
		"lecture par blocs de 1024 + mots devinés d’après le texte": fr.Settings([]string{"ub/1024", "spec/ngram"}), "zz/9": en.Settings([]string{"zz/9"}),
	} {
		if got != want {
			t.Errorf("%q, want %q", got, want)
		}
	}
}
