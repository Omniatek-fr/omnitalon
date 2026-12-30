//go:build !windows

package launch

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestExecWordQuoting(t *testing.T) {
	for in, want := range map[string]string{
		"/opt/omni/omnitalon": "/opt/omni/omnitalon",
		"--trial":             "--trial",
		"42":                  "42",
		"/home/a b/omni":      `"/home/a b/omni"`,
		"100%":                "100%%",
		`a"b`:                 `"a\"b"`,
		"$HOME":               `"\$HOME"`,
		`c\d`:                 `"c\\\\d"`,
		"it's":                `"it's"`,
		"":                    `""`,
		"é":                   "é",
	} {
		if got := execWord(in); got != want {
			t.Errorf("%q: %s want %s", in, got, want)
		}
	}
}

func TestDesktopFileOnAFrenchDesktop(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_DESKTOP_DIR", "")
	t.Setenv("XDG_CONFIG_HOME", "")
	if err := os.MkdirAll(filepath.Join(home, ".config"), 0o755); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(home, ".config", "user-dirs.dirs"), []byte("# x\nXDG_DESKTOP_DIR=\"$HOME/Bureau\"\n"), 0o644)
	os.MkdirAll(filepath.Join(home, "Bureau"), 0o755)
	path, err := CreateShortcut(Shortcut{Name: "Qwen: 4B", Program: filepath.Join(home, "my apps", "omnitalon"), Args: LaunchArgs(7),
		Icon: "/i/omnitalon.png"})
	if err != nil {
		t.Fatal(err)
	}
	if path != filepath.Join(home, "Bureau", "Omnitalon - Qwen 4B.desktop") {
		t.Fatal(path)
	}
	b, _ := os.ReadFile(path)
	want := "Exec=\"" + home + "/my apps/omnitalon\" launch --trial 7\n"
	if !strings.Contains(string(b), want) || !strings.Contains(string(b), "Terminal=false") || !strings.Contains(string(b), "Icon=/i/omnitalon.png") {
		t.Fatalf("%s", b)
	}
	if st, _ := os.Stat(path); st.Mode()&0o100 == 0 {
		t.Fatal("not executable")
	}
	// Without a desktop folder, the entry goes to the applications menu.
	os.RemoveAll(filepath.Join(home, "Bureau"))
	path, err = CreateShortcut(Shortcut{Name: "m", Program: "/x/omnitalon", Args: LaunchArgs(1)})
	if err != nil || filepath.Dir(path) != filepath.Join(home, ".local", "share", "applications") {
		t.Fatalf("%s %v", path, err)
	}
}
