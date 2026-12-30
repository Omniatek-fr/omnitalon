package launch

import (
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/Omniatek-fr/omnitalon/internal/fault"
)

// Shells that Command writes for.
const (
	PowerShell = "powershell"
	Cmd        = "cmd"
	Bash       = "bash"
)

var (
	envName   = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	plainBash = regexp.MustCompile(`^[A-Za-z0-9_@%+=:,./-]+$`)
	plainWin  = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)
)

// Command writes the line that starts s in a shell: the environment the engine needs, the program with its full
// path, every option. One line, to paste at the prompt.
//
// In cmd, a percent sign stays as it is, as it must at the prompt; a name between two percent signs that the
// environment of this program defines would be replaced by the shell, so such a line is refused. A double quote
// inside a word is refused in PowerShell and in cmd, which cannot pass it to a program alike on every version.
func Command(shell string, s Spec) (string, error) {
	var env, words []string
	for _, kv := range s.Env {
		name, value, ok := strings.Cut(kv, "=")
		if !ok || !envName.MatchString(name) {
			return "", bad("environment", kv)
		}
		q, err := quote(shell, value)
		if err != nil {
			return "", err
		}
		switch shell {
		case PowerShell:
			// A bare word after "=" is a command for PowerShell: the value is always a string.
			if q, err = quoteAlways(value); err != nil {
				return "", err
			}
			env = append(env, "$env:"+name+"="+q+";")
		case Cmd:
			if q, err = quote(shell, name+"="+value); err != nil {
				return "", err
			}
			env = append(env, "set "+q+" &&")
		case Bash:
			env = append(env, name+"="+q)
		}
	}
	for _, w := range append([]string{s.Bin}, s.Args...) {
		q, err := quote(shell, w)
		if err != nil {
			return "", err
		}
		words = append(words, q)
	}
	line := strings.Join(words, " ")
	switch shell {
	case PowerShell:
		line = "& " + line
	case Cmd, Bash:
	default:
		return "", bad("shell", shell)
	}
	return strings.TrimSpace(strings.Join(env, " ") + " " + line), nil
}

func bad(what, value string) error {
	return fault.New("internal", errors.New("cannot write "+what), "what", what, "value", value)
}

// quoteAlways is the PowerShell string of w.
func quoteAlways(w string) (string, error) {
	if strings.ContainsAny(w, "\"\x00\r\n") {
		return "", bad("word", w)
	}
	for _, r := range "\u2018\u2019\u201a\u201b'" {
		w = strings.ReplaceAll(w, string(r), string(r)+string(r))
	}
	return "'" + w + "'", nil
}

// expands says that cmd would replace a part of w by the value of a variable: it reads from every percent sign to the
// next one, and cuts the name at a colon (%NAME:~0,3%, %NAME:a=b%).
func expands(w string) bool {
	for i := 0; i < len(w); i++ {
		if w[i] != '%' {
			continue
		}
		j := strings.IndexByte(w[i+1:], '%')
		if j < 0 {
			return false
		}
		name, _, _ := strings.Cut(w[i+1:i+1+j], ":")
		if _, set := lookup(name); set && name != "" {
			return true
		}
	}
	return false
}

func quote(shell, w string) (string, error) {
	if strings.ContainsAny(w, "\x00\r\n") {
		return "", bad("word", w)
	}
	switch shell {
	case Bash:
		if plainBash.MatchString(w) && !strings.HasPrefix(w, "~") {
			return w, nil
		}
		return "'" + strings.ReplaceAll(w, "'", `'\''`) + "'", nil
	case PowerShell:
		if strings.Contains(w, `"`) {
			return "", bad("word", w)
		}
		if plainWin.MatchString(w) {
			return w, nil
		}
		return quoteAlways(w) // PowerShell also reads the typographic quotes as single quotes
	case Cmd:
		if strings.Contains(w, `"`) {
			return "", bad("word", w)
		}
		if expands(w) {
			return "", bad("percent", w)
		}
		if plainWin.MatchString(w) {
			return w, nil
		}
		// A backslash before the closing quote would escape it for the program.
		trail := len(w) - len(strings.TrimRight(w, `\`))
		return `"` + w + strings.Repeat(`\`, trail) + `"`, nil
	}
	return "", fmt.Errorf("shell %q", shell)
}
