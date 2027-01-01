package api_test

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/Omniatek-fr/omnitalon/internal/api"
	"github.com/Omniatek-fr/omnitalon/internal/fault"
	"github.com/Omniatek-fr/omnitalon/internal/hardware"
	"github.com/Omniatek-fr/omnitalon/internal/models"
	"github.com/Omniatek-fr/omnitalon/internal/share"
)

// codes reads in the Go sources every code that the program can give: the first argument of fault.New, of the notes of an
// answer and of the problems of a plan, the constants Code..., and the codes of package choice.
func codes(t *testing.T) map[string]string {
	found := map[string]string{} // code: where
	shape := regexp.MustCompile(`^[a-z]+(\.[a-z]+)?$`)
	add := func(e ast.Expr, files *token.FileSet) bool {
		lit, ok := e.(*ast.BasicLit)
		if !ok || lit.Kind != token.STRING {
			return false
		}
		if code, err := strconv.Unquote(lit.Value); err == nil && shape.MatchString(code) {
			found[code] = files.Position(e.Pos()).String()
		}
		return true
	}
	for _, root := range []string{"..", "../../cmd"} {
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() && (d.Name() == "testdata" || d.Name() == "servertest") {
				return cmpSkip(err)
			}
			if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			files := token.NewFileSet()
			file, err := parser.ParseFile(files, path, nil, 0)
			if err != nil {
				return err
			}
			ast.Inspect(file, func(n ast.Node) bool {
				switch x := n.(type) {
				case *ast.CallExpr:
					name := ""
					switch f := x.Fun.(type) {
					case *ast.SelectorExpr:
						if p, ok := f.X.(*ast.Ident); ok {
							name = p.Name + "." + f.Sel.Name
						}
					case *ast.Ident:
						name = f.Name
					}
					if (name == "fault.New" || name == "s.note" || name == "problem") && !add(x.Args[0], files) {
						switch v := x.Args[0].(type) { // the codes of these are collected where they are made
						case *ast.SelectorExpr:
							if v.Sel.Name == "Out" || strings.HasPrefix(v.Sel.Name, "Code") {
								return true
							}
						case *ast.Ident:
							if v.Name == "code" { // inside note and problem, or from a constant
								return true
							}
						}
						t.Errorf("%s: the code is not a literal", files.Position(x.Pos()))
					}
				case *ast.ValueSpec:
					for i, name := range x.Names {
						if strings.HasPrefix(name.Name, "Code") && name.Name != "Code" && i < len(x.Values) {
							add(x.Values[i], files)
						}
					}
				case *ast.AssignStmt:
					if s, ok := x.Lhs[0].(*ast.SelectorExpr); ok && s.Sel.Name == "Out" {
						add(x.Rhs[0], files)
					}
				}
				return true
			})
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return found
}

func cmpSkip(err error) error {
	if err != nil {
		return err
	}
	return filepath.SkipDir
}

func TestEveryCodeHasItsSentences(t *testing.T) {
	found := codes(t)
	if len(found) < 40 {
		t.Fatalf("only %d codes found: %v", len(found), slices.Sorted(maps.Keys(found)))
	}
	contract, err := os.ReadFile("../../docs/architecture.md")
	if err != nil {
		t.Fatal(err)
	}
	texts := map[string]map[string]string{}
	for _, lang := range []string{"fr", "en"} {
		b, err := os.ReadFile("../../web/src/i18n/" + lang + ".json")
		if err != nil {
			t.Fatal(err)
		}
		one := map[string]string{}
		if err := json.Unmarshal(b, &one); err != nil {
			t.Fatal(err)
		}
		texts[lang] = one
	}
	for code, where := range found {
		for lang, one := range texts {
			if one["fault."+code] == "" {
				t.Errorf("%s.json has no sentence for %s (%s)", lang, code, where)
			}
		}
		if !strings.Contains(string(contract), "`"+code+"`") {
			t.Errorf("docs/architecture.md does not list %s (%s)", code, where)
		}
	}
	for key := range texts["en"] { // a sentence that nothing says
		if code, ok := strings.CutPrefix(key, "fault."); ok && strings.Count(code, ".") <= 1 && found[code] == "" {
			t.Errorf("en.json: no Go code gives %s", key)
		}
	}
}

// The types of the interface are those of the program, field by field.
func TestTypesOfTheInterface(t *testing.T) {
	b, err := os.ReadFile("../../web/src/api.ts")
	if err != nil {
		t.Fatal(err)
	}
	types := map[string]string{}
	for _, part := range strings.Split(string(b), "export type ")[1:] {
		if name, body, ok := strings.Cut(part, " = "); ok {
			body, _, _ = strings.Cut(body, "\n\n")
			body, _, _ = strings.Cut(body, "\nexport ")
			types[name] = body
		}
	}
	field := regexp.MustCompile(`(\w+)\??:`)
	names := func(ts string) map[string]bool {
		out := map[string]bool{}
		text := regexp.MustCompile(`"[^"]*"`).ReplaceAllString(ts, "") // values
		depth := 0
		var top strings.Builder
		for _, r := range text {
			if r == '}' {
				depth--
			}
			if depth <= 1 {
				top.WriteRune(r)
			}
			if r == '{' {
				depth++
			}
		}
		for _, m := range field.FindAllStringSubmatch(top.String(), -1) {
			out[m[1]] = true
		}
		return out
	}
	for name, v := range map[string]any{"Fault": fault.Fault{}, "Card": hardware.Card{}, "Program": hardware.Program{}, "Machine": hardware.Machine{},
		"Present": api.Present{}, "PC": api.PC{}, "Need": api.Need{}, "Keep": api.Keep{}, "KeepChoice": api.KeepChoice{}, "Offer": models.Offer{}, "Planned": api.Planned{}, "Plan": api.Plan{},
		"Ranked": api.Ranked{}, "Tally": api.Tally{}, "Run": api.Run{}, "Live": api.Live{}, "Option": api.Option{}, "Answer": api.Answer{}, "Tuning": api.Tuning{},
		"Family": api.Family{}, "Details": api.Details{}, "Launched": api.Launched{}, "Export": api.Export{}, "Settings": api.Settings{},
		"Trial": api.Trial{}, "Ask": api.Ask{}, "Picked": api.Picked{}, "Folder": api.Folder{}, "Share": share.Text{}} {
		ts, ok := types[name]
		if !ok {
			t.Errorf("api.ts has no type %s", name)
			continue
		}
		got := names(ts)
		if name == "Option" {
			maps.Copy(got, names(types["Ranked"]))
		}
		want := map[string]bool{}
		tags(reflect.TypeOf(v), want)
		for f := range want {
			if !got[f] {
				t.Errorf("api.ts: %s has no %s", name, f)
			}
		}
		for f := range got {
			if !want[f] {
				t.Errorf("api.ts: %s has %s, that the program does not send", name, f)
			}
		}
	}
}

func tags(t reflect.Type, into map[string]bool) {
	for i := range t.NumField() {
		f := t.Field(i)
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		switch {
		case f.Anonymous && name == "":
			tags(f.Type, into)
		case name != "-":
			into[name] = true
		}
	}
}
