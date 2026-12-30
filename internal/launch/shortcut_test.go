package launch

import (
	"path/filepath"
	"testing"
)

func TestShortcutProgramIsAlwaysAbsoluteAndCreateRefusesRelative(t *testing.T) {
	for _, self := range []string{"omnitalon", "./omnitalon.exe", `.\omnitalon.exe`} {
		if p := ShortcutProgram(self); !filepath.IsAbs(p) {
			t.Errorf("%q gives %q", self, p)
		}
	}
	if _, err := CreateShortcut(Shortcut{Name: "m", Program: "omnitalon", Args: LaunchArgs(1), Dir: t.TempDir()}); err == nil {
		t.Fatal("a relative program was accepted")
	}
}
