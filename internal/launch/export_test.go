package launch

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Omniatek-fr/omnitalon/internal/measure"
)

func exportTarget(files ...string) Target {
	return Target{Model: "Qwen3.5-4B/q4_k_m", Thinking: "switchable",
		Measured: []string{"srv", "-fa", "on"},
		Config: measure.Config{Ctx: 16384, Files: files, Settings: []string{"ub/1024", "cache/q8"},
			Sampling: map[string]any{"temp": 0.7, "top_k": float64(20), "presence_penalty": 1.5}}}
}

func TestOllamaExportKeepsWhatAModelfileCanHold(t *testing.T) {
	e, err := Ollama(exportTarget("/m/my models/a.gguf"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"FROM \"/m/my models/a.gguf\"\n", "PARAMETER num_ctx 16384\n", "PARAMETER temperature 0.7\n",
		"PARAMETER top_k 20\n", "ollama create omnitalon-qwen3.5-4b-q4_k_m -f Modelfile\n"} {
		if !strings.Contains(e.Text, want) {
			t.Errorf("missing %q in\n%s", want, e.Text)
		}
	}
	if !slices.Equal(e.Kept, []string{"ctx", "temp", "top_k"}) ||
		!slices.Equal(e.Lost, []string{"ub/1024", "cache/q8", "think", "flash_attn", "presence_penalty"}) {
		t.Fatalf("kept %v lost %v", e.Kept, e.Lost)
	}
}

func TestOllamaExportNamesEveryShardWithOneWildcard(t *testing.T) {
	e, err := Ollama(exportTarget("/m/big-00001-of-00002.gguf", "/m/big-00002-of-00002.gguf"))
	if err != nil || !strings.Contains(filepath.ToSlash(e.Text), "FROM /m/big-*.gguf\n") || strings.Count(e.Text, "FROM") != 1 {
		t.Fatalf("%v\n%s", err, e.Text)
	}
	e, _ = Ollama(exportTarget("/m/a.gguf", "/n/b.gguf"))
	if strings.Count(e.Text, "FROM") != 2 {
		t.Fatalf("%s", e.Text)
	}
}

func TestLMStudioExportLinksAndLoads(t *testing.T) {
	e, err := LMStudio(exportTarget("/m/it's/a.gguf"), Bash)
	if err != nil {
		t.Fatal(err)
	}
	want := "lms import '/m/it'\\''s/a.gguf' --user-repo omnitalon/qwen3.5-4b-q4_k_m --hard-link --yes\n"
	if !strings.Contains(e.Text, want) || !strings.Contains(e.Text, "lms load omnitalon/qwen3.5-4b-q4_k_m/a.gguf --context-length 16384 --identifier qwen3.5-4b-q4_k_m\n") {
		t.Fatalf("%s", e.Text)
	}
	if !slices.Equal(e.Kept, []string{"ctx"}) || !slices.Contains(e.Lost, "temp") || !slices.Contains(e.Lost, "cache/q8") {
		t.Fatalf("kept %v lost %v", e.Kept, e.Lost)
	}
}

func TestLMStudioKeepsOrReportsGPUPlacement(t *testing.T) {
	for where, want := range map[string]string{"card": " --gpu max", "ram": " --gpu off"} {
		tg := exportTarget("/m/a.gguf")
		tg.Where = where
		e, _ := LMStudio(tg, Bash)
		if !strings.Contains(e.Text, want+" --identifier") || !slices.Contains(e.Kept, "gpu") || slices.Contains(e.Lost, "gpu") {
			t.Errorf("%s: %s %v %v", where, e.Text, e.Kept, e.Lost)
		}
	}
	tg := exportTarget("/m/a.gguf")
	tg.Where = "spill"
	if e, _ := LMStudio(tg, Bash); strings.Contains(e.Text, "--gpu") || !slices.Contains(e.Lost, "gpu") {
		t.Fatalf("%s %v", e.Text, e.Lost)
	}
}
