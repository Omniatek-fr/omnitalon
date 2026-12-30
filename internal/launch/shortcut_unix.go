//go:build !windows

package launch

import (
	"bufio"
	"os"
	"path/filepath"
	"strings"
)

// CreateShortcut writes a .desktop file and returns its path. Without a desktop folder it goes to the applications
// menu of the user.
func CreateShortcut(s Shortcut) (string, error) {
	if err := checkShortcut(s); err != nil {
		return "", err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	dir := s.Dir
	if dir == "" {
		dir = desktopDir(os.Getenv, home)
		if st, err := os.Stat(dir); err != nil || !st.IsDir() {
			dir = filepath.Join(home, ".local", "share", "applications")
		}
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	path := filepath.Join(dir, fileName(s.Name)+".desktop")
	return path, os.WriteFile(path, []byte(desktopEntry(s)), 0o755)
}

// desktopDir reads XDG_DESKTOP_DIR from the environment, then from user-dirs.dirs; a French desktop is "Bureau".
func desktopDir(env func(string) string, home string) string {
	if d := env("XDG_DESKTOP_DIR"); d != "" {
		return d
	}
	conf := env("XDG_CONFIG_HOME")
	if conf == "" {
		conf = filepath.Join(home, ".config")
	}
	if f, err := os.Open(filepath.Join(conf, "user-dirs.dirs")); err == nil {
		defer f.Close()
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			if v, ok := strings.CutPrefix(strings.TrimSpace(sc.Text()), "XDG_DESKTOP_DIR="); ok {
				v = strings.Trim(v, `"`)
				return strings.ReplaceAll(v, "$HOME", home)
			}
		}
	}
	return filepath.Join(home, "Desktop")
}

func desktopEntry(s Shortcut) string {
	words := make([]string, 0, len(s.Args)+1)
	for _, w := range append([]string{s.Program}, s.Args...) {
		words = append(words, execWord(w))
	}
	var b strings.Builder
	b.WriteString("[Desktop Entry]\nType=Application\nVersion=1.0\n")
	b.WriteString("Name=" + valueString("Omnitalon - "+s.Name) + "\n")
	b.WriteString("Exec=" + strings.Join(words, " ") + "\n")
	if s.Icon != "" {
		b.WriteString("Icon=" + valueString(s.Icon) + "\n")
	}
	b.WriteString("Terminal=false\nCategories=Utility;\n")
	return b.String()
}

// valueString escapes a value of type string of the Desktop Entry specification.
func valueString(v string) string {
	r := strings.NewReplacer(`\`, `\\`, "\n", `\n`, "\r", `\r`, "\t", `\t`)
	return r.Replace(v)
}

// execWord writes one argument of Exec. The specification quotes with double quotes, puts a backslash before
// ", `, $ and \, applies the string escaping on top (a literal backslash takes four), and doubles the percent sign
// that starts a field code.
func execWord(w string) string {
	w = strings.ReplaceAll(w, "%", "%%")
	if w != "" && !strings.ContainsAny(w, " \t\n\"'\\><~|&;$*?#()`") {
		return w
	}
	r := strings.NewReplacer(`\`, `\\\\`, `"`, `\"`, "`", "\\`", `$`, `\$`, "\n", `\n`, "\t", `\t`)
	return `"` + r.Replace(w) + `"`
}
