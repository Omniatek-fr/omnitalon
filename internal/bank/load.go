package bank

import (
	"bytes"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
)

//go:embed data
var embedded embed.FS

func dataFS() fs.FS {
	data, err := fs.Sub(embedded, "data")
	if err != nil {
		panic(err)
	}
	return data
}

const defaultMaxSteps = 6

// settings is bank.toml.
type settings struct {
	Version        string            `toml:"version"`
	Canary         string            `toml:"canary"`
	Complete       bool              `toml:"complete"`
	MaxTokensThink int               `toml:"max_tokens_think"`
	Needs          map[string]need   `toml:"needs"`
	Families       map[string]family `toml:"families"`
}

type family struct {
	Questions int `toml:"questions"`
	MaxTokens int `toml:"max_tokens"`
}

// Problem is a fault in the files of the bank.
type Problem struct {
	File string // name in the data folder
	ID   string // of the question, "" when the fault is in the file
	Text string
}

func (p Problem) String() string {
	if p.ID == "" {
		return p.File + ": " + p.Text
	}
	return p.File + ": " + p.ID + ": " + p.Text
}

// Load reads the bank inside the program. It refuses an unknown key, a question without one of its languages and an
// identifier used twice. The content is checked by Check.
func Load() (*Bank, error) {
	b, _, problems, err := loadAll()
	if err != nil {
		return nil, err
	}
	var errs []error
	for _, p := range problems {
		errs = append(errs, errors.New(p.String()))
	}
	if len(errs) > 0 {
		return nil, errors.Join(errs...)
	}
	return b, nil
}

func loadAll() (*Bank, settings, []Problem, error) {
	data := dataFS()
	set, err := loadSettings(data)
	if err != nil {
		return nil, set, nil, err
	}
	names, err := fs.Glob(data, "*.toml")
	if err != nil {
		return nil, set, nil, err
	}
	names = slices.DeleteFunc(names, func(name string) bool { return name == "bank.toml" })
	b := &Bank{Version: set.Version, Canary: set.Canary, needs: set.Needs}
	questions, problems := loadFiles(data, names, set)
	b.Questions = questions
	return b, set, problems, nil
}

func loadSettings(data fs.FS) (settings, error) {
	var set settings
	md, err := toml.DecodeFS(data, "bank.toml", &set)
	if err != nil {
		return set, fmt.Errorf("bank.toml: %w", err)
	}
	if unknown := md.Undecoded(); len(unknown) > 0 {
		return set, fmt.Errorf("bank.toml: unknown key %s", unknown[0])
	}
	return set, nil
}

// loadFiles reads the files it is given, and goes on after a fault. The questions come sorted by id.
func loadFiles(data fs.FS, names []string, set settings) ([]Question, []Problem) {
	var questions []Question
	var problems []Problem
	files := map[string]string{} // by question
	for _, name := range names {
		list, bad := loadFile(data, name, set)
		problems = append(problems, bad...)
		for _, q := range list {
			if other, ok := files[q.ID]; ok {
				problems = append(problems, Problem{name, q.ID, "this id is already in " + other})
				continue
			}
			files[q.ID] = name
			questions = append(questions, q)
		}
	}
	slices.SortFunc(questions, func(a, b Question) int { return strings.Compare(a.ID, b.ID) })
	return questions, problems
}

var (
	fileName = regexp.MustCompile(`^([a-z_]+)-\d\d\.toml$`)
	idName   = regexp.MustCompile(`^([a-z_]+)\.[a-z0-9-]+$`)
)

func loadFile(data fs.FS, name string, set settings) ([]Question, []Problem) {
	fail := func(text string) ([]Question, []Problem) { return nil, []Problem{{name, "", text}} }
	m := fileName.FindStringSubmatch(name)
	if m == nil {
		return fail("the name must be <family>-<nn>.toml")
	}
	family, known := set.Families[m[1]]
	if !known {
		return fail("unknown family " + m[1])
	}
	raw, err := fs.ReadFile(data, name)
	if err != nil {
		return fail(err.Error())
	}
	var content map[string]any
	if _, err := toml.Decode(string(raw), &content); err != nil {
		var parse toml.ParseError
		if errors.As(err, &parse) {
			return fail(fmt.Sprintf("line %d: %s", parse.Position.Line, parse.Message))
		}
		return fail(err.Error())
	}
	for key := range content {
		if key != "canary" && key != "question" {
			return fail("unknown key " + key)
		}
	}
	if content["canary"] != set.Canary {
		return fail("the first key must be canary, with the text of bank.toml")
	}
	list, ok := content["question"].([]map[string]any)
	if !ok {
		return fail("no [[question]]")
	}

	var questions []Question
	var problems []Problem
	for i, fields := range list {
		q, err := readQuestion(data, fields, set)
		if err == nil && q.Family != m[1] {
			err = fmt.Errorf("the id must begin with %q", m[1]+".")
		}
		if err != nil {
			id, _ := fields["id"].(string)
			if id == "" {
				id = fmt.Sprintf("question %d of the file", i+1)
			}
			problems = append(problems, Problem{name, id, err.Error()})
			continue
		}
		q.file, q.maxTokens, q.maxThinkTokens = name, family.MaxTokens, set.MaxTokensThink
		questions = append(questions, q)
	}
	return questions, problems
}

// readQuestion goes through JSON: the check and the arguments of the tools end up there, and one decoder then refuses the
// unknown keys and the wrong types of the rest.
func readQuestion(data fs.FS, fields map[string]any, set settings) (Question, error) {
	if err := onlyPlain(fields); err != nil {
		return Question{}, err
	}
	raw, err := json.Marshal(fields)
	if err != nil {
		return Question{}, err
	}
	var in struct {
		ID            string          `json:"id"`
		Level         string          `json:"level"`
		Skill         string          `json:"skill"`
		Document      string          `json:"document"`
		AnswerDiffers string          `json:"answer_differs"`
		MaxSteps      int             `json:"max_steps"`
		Check         json.RawMessage `json:"check"`
		FR            *Text           `json:"fr"`
		EN            *Text           `json:"en"`
	}
	if err := strict(raw, &in); err != nil {
		return Question{}, err
	}
	m := idName.FindStringSubmatch(in.ID)
	switch {
	case m == nil:
		return Question{}, errors.New("the id must be <family>.<name>, in small letters, digits and hyphens")
	case in.FR == nil || in.EN == nil:
		return Question{}, errors.New("both [question.fr] and [question.en] are needed")
	case in.Check != nil && (in.FR.Check != nil || in.EN.Check != nil), in.Check == nil && (in.FR.Check == nil || in.EN.Check == nil):
		return Question{}, errors.New("the check is either [question.check] or both [question.fr.check] and [question.en.check]")
	}
	q := Question{ID: in.ID, Family: m[1], Level: in.Level, Skill: in.Skill, Document: in.Document, FR: *in.FR, EN: *in.EN,
		answerDiffers: in.AnswerDiffers, maxSteps: in.MaxSteps}
	if q.maxSteps == 0 {
		q.maxSteps = defaultMaxSteps
	}
	for lang, t := range map[string]*Text{"fr": &q.FR, "en": &q.EN} {
		if in.Check != nil {
			t.Check = in.Check
		}
		if q.Document != "" {
			if t.Source != "" {
				return Question{}, errors.New("a question has a source or a document, not both")
			}
			if t.Source, err = readDocument(data, q.Document, lang, set.Canary); err != nil {
				return Question{}, err
			}
		}
		for _, s := range []*string{&t.System, &t.Source, &t.Prompt} {
			*s = strings.TrimSpace(*s)
		}
		for i := range t.Messages {
			t.Messages[i].Content = strings.TrimSpace(t.Messages[i].Content)
		}
	}
	return q, nil
}

// readDocument leaves out the first line, which holds the canary.
func readDocument(data fs.FS, name, lang, canary string) (string, error) {
	file := path.Join("documents", name+"."+lang+".md")
	raw, err := fs.ReadFile(data, file)
	if err != nil {
		return "", err
	}
	first, rest, _ := strings.Cut(string(raw), "\n")
	if strings.TrimSpace(first) != "<!-- "+canary+" -->" {
		return "", fmt.Errorf("%s: the first line must be <!-- canary --> with the text of bank.toml", file)
	}
	return rest, nil
}

// onlyPlain refuses the dates of TOML, which would change form on their way to the model.
func onlyPlain(v any) error {
	switch v := v.(type) {
	case time.Time:
		return errors.New("write dates and times between quotes")
	case map[string]any:
		for _, x := range v {
			if err := onlyPlain(x); err != nil {
				return err
			}
		}
	case []map[string]any:
		for _, x := range v {
			if err := onlyPlain(x); err != nil {
				return err
			}
		}
	case []any:
		for _, x := range v {
			if err := onlyPlain(x); err != nil {
				return err
			}
		}
	}
	return nil
}

func strict(raw []byte, out any) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	return dec.Decode(out)
}
