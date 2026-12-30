package launch

import (
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/Omniatek-fr/omnitalon/internal/api"
	"github.com/Omniatek-fr/omnitalon/internal/engine/llamacpp"
	"github.com/Omniatek-fr/omnitalon/internal/fault"
)

// The two exports only write text for the user to read and run. They never run the other program and never write in
// its folders. Formats come from the official pages:
//   - https://docs.ollama.com/modelfile (FROM with a GGUF file or a wildcard for shards, PARAMETER names, ollama create -f)
//   - https://lmstudio.ai/docs/cli/local-models/import (lms import, --hard-link, --user-repo, --yes)
//   - https://lmstudio.ai/docs/cli/local-models/load (lms load, --context-length, --gpu, --identifier)
//
// Text holds sections that begin with a line "### <name>". Kept and Lost use the names of the measure's settings:
// "ctx", the sampling keys ("temp", "top_k"...), "think", "flash_attn", and the stable names of Config.Settings.

var (
	shard      = regexp.MustCompile(`^(.*)-\d{5}-of-\d{5}\.gguf$`)
	slugUnsafe = regexp.MustCompile(`[^a-z0-9._-]+`)
)

// ollamaParams maps a sampling key of the measure to the PARAMETER of a Modelfile. presence_penalty has none.
var ollamaParams = [][2]string{{"temp", "temperature"}, {"top_k", "top_k"}, {"top_p", "top_p"}, {"min_p", "min_p"},
	{"repeat_penalty", "repeat_penalty"}}

func slug(id string) string {
	s := strings.Trim(slugUnsafe.ReplaceAllString(strings.ToLower(id), "-"), "-.")
	if s == "" {
		return "model"
	}
	return s
}

// lostCommon lists what no export carries: tuning settings, thinking, flash attention.
func lostCommon(t Target) []string {
	lost := slices.Clone(t.Config.Settings)
	if t.Thinking != "" && t.Thinking != "none" {
		lost = append(lost, "think")
	}
	for i, a := range t.Measured {
		if (a == "-fa" || a == "--flash-attn") && i+1 < len(t.Measured) && t.Measured[i+1] == "on" {
			lost = append(lost, "flash_attn")
		}
	}
	return lost
}

// Ollama writes the Modelfile and the command that makes the model in Ollama, from the files of the answer.
func Ollama(t Target) (api.Export, error) {
	if len(t.Config.Files) == 0 {
		return api.Export{}, fault.New("internal", nil, "what", "files")
	}
	var b strings.Builder
	b.WriteString("### Modelfile\n")
	for _, from := range ollamaFrom(t.Config.Files) {
		b.WriteString("FROM " + from + "\n")
	}
	kept := []string{}
	if t.Config.Ctx > 0 {
		b.WriteString("PARAMETER num_ctx " + strconv.Itoa(t.Config.Ctx) + "\n")
		kept = append(kept, "ctx")
	}
	lost := lostCommon(t)
	for _, p := range ollamaParams {
		if v, ok := llamacpp.Number(t.Config.Sampling[p[0]]); ok {
			b.WriteString("PARAMETER " + p[1] + " " + v + "\n")
			kept = append(kept, p[0])
		}
	}
	if _, ok := llamacpp.Number(t.Config.Sampling["presence_penalty"]); ok {
		lost = append(lost, "presence_penalty")
	}
	b.WriteString("### Command\nollama create " + "omnitalon-" + slug(t.Model) + " -f Modelfile\n")
	return api.Export{Text: b.String(), Kept: kept, Lost: lost}, nil
}

// ollamaFrom gives one FROM value: the file, or a wildcard that matches every shard of a split model.
func ollamaFrom(files []string) []string {
	if len(files) > 1 {
		if m := shard.FindStringSubmatch(filepath.Base(files[0])); m != nil {
			same := true
			for _, f := range files {
				same = same && filepath.Dir(f) == filepath.Dir(files[0]) && strings.HasPrefix(filepath.Base(f), m[1]+"-")
			}
			if same {
				return []string{modelfilePath(filepath.Join(filepath.Dir(files[0]), m[1]+"-*.gguf"))}
			}
		}
	}
	out := make([]string, len(files))
	for i, f := range files {
		out[i] = modelfilePath(f)
	}
	return out
}

// modelfilePath quotes a path that holds a space. The page of Ollama does not say how a path with spaces is read.
func modelfilePath(p string) string {
	if strings.ContainsAny(p, " \t\"") {
		return `"` + strings.ReplaceAll(p, `"`, `\"`) + `"`
	}
	return p
}

// LMStudio writes the commands that bring the files into LM Studio by hard link, and load the model with its context.
func LMStudio(t Target, shell string) (api.Export, error) {
	if len(t.Config.Files) == 0 {
		return api.Export{}, fault.New("internal", nil, "what", "files")
	}
	repo := "omnitalon/" + slug(t.Model)
	var b strings.Builder
	b.WriteString("### Import\n")
	for _, f := range t.Config.Files {
		q, err := quote(shell, f)
		if err != nil {
			return api.Export{}, err
		}
		b.WriteString("lms import " + q + " --user-repo " + repo + " --hard-link --yes\n")
	}
	load := repo + "/" + filepath.Base(t.Config.Files[0])
	q, err := quote(shell, load)
	if err != nil {
		return api.Export{}, err
	}
	kept := []string{}
	b.WriteString("### Load\nlms load " + q)
	if t.Config.Ctx > 0 {
		b.WriteString(" --context-length " + strconv.Itoa(t.Config.Ctx))
		kept = append(kept, "ctx")
	}
	lost := lostCommon(t)
	switch t.Where { // lms load --gpu: max, off or a ratio
	case "card":
		b.WriteString(" --gpu max")
		kept = append(kept, "gpu")
	case "ram":
		b.WriteString(" --gpu off")
		kept = append(kept, "gpu")
	default: // a split has no ratio the measure knows: LM Studio chooses
		lost = append(lost, "gpu")
	}
	b.WriteString(" --identifier " + slug(t.Model) + "\n")
	for _, p := range ollamaParams {
		if _, ok := llamacpp.Number(t.Config.Sampling[p[0]]); ok {
			lost = append(lost, p[0])
		}
	}
	if _, ok := llamacpp.Number(t.Config.Sampling["presence_penalty"]); ok {
		lost = append(lost, "presence_penalty")
	}
	return api.Export{Text: b.String(), Kept: kept, Lost: lost}, nil
}
