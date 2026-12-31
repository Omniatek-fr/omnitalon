package launch

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"unicode"

	"github.com/Omniatek-fr/omnitalon/internal/fault"
)

// Shortcut is a launcher on the desktop that runs "omnitalon launch --trial <id>".
type Shortcut struct {
	Name    string   // of the model; the file is "Omnitalon - <Name>"
	Program string   // the program to run: see ShortcutProgram
	Args    []string // see LaunchArgs
	Icon    string   // an .ico on Windows, a .png on Linux, an .icns on macOS; may be empty
	Dir     string   // where to write; empty: the desktop of the user
}

// LaunchArgs is the command line of a shortcut. The program starts, starts the model of the trial, and opens its
// page showing the running model and the stop button.
func LaunchArgs(trialID int64) []string {
	return []string{"launch", "--trial", strconv.FormatInt(trialID, 10)}
}

// ShortcutProgram is the absolute path of the program a shortcut runs. A relative self (os.Args[0] as typed at the
// prompt, "omnitalon" or ".\\omnitalon.exe") is replaced by the running executable. On Windows the build without
// console that sits next to it wins when it is there, so that a double click opens no black window; not under Smart App
// Control, which may refuse it: the program that runs was accepted.
func ShortcutProgram(self string) string {
	if !filepath.IsAbs(self) {
		if exe, err := os.Executable(); err == nil {
			self = exe
		} else if abs, err := filepath.Abs(self); err == nil {
			self = abs
		}
	}
	if real, err := filepath.EvalSymlinks(self); err == nil {
		self = real
	}
	if runtime.GOOS == "windows" && !smartAppControl() {
		gui := filepath.Join(filepath.Dir(self), "omnitalonw.exe")
		if st, err := os.Stat(gui); err == nil && st.Mode().IsRegular() {
			return gui
		}
	}
	return self
}

// checkShortcut refuses a shortcut that would do nothing when double clicked: a relative program.
func checkShortcut(s Shortcut) error {
	if !filepath.IsAbs(s.Program) {
		return fault.New("internal", errors.New("the program of a shortcut must be an absolute path"), "program", s.Program)
	}
	return nil
}

// fileName keeps what every file system accepts.
func fileName(name string) string {
	s := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || strings.ContainsRune(`<>:"/\|?*`, r) {
			return ' '
		}
		return r
	}, "Omnitalon - "+name)
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > 80 {
		s = strings.TrimSpace(string(r[:80]))
	}
	return strings.TrimRight(s, ". ")
}
