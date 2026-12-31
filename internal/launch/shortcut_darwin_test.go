package launch

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// The Finder's way: open, twice, because the second double click must work too.
func TestShortcutOpens(t *testing.T) {
	root := t.TempDir()
	said := filepath.Join(root, "said")
	program := filepath.Join(root, "omni talon")
	write(t, program, "#!/bin/sh\necho \"$@\" >>'"+said+"'\nsleep 3\n")
	os.Chmod(program, 0o755)
	path, err := CreateShortcut(Shortcut{Name: "Qwen: 4B", Program: program, Args: LaunchArgs(7), Dir: filepath.Join(root, "Desktop")})
	if err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("/usr/bin/plutil", "-lint", filepath.Join(path, "Contents", "Info.plist")).CombinedOutput(); err != nil {
		t.Errorf("%v: %s", err, out)
	}
	want := ""
	for range 2 {
		if out, err := exec.Command("/usr/bin/open", "-g", path).CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
		want += "launch --trial 7\n"
		var got []byte
		for range 100 {
			if got, _ = os.ReadFile(said); string(got) == want {
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
		if string(got) != want {
			t.Fatalf("the program received %q, want %q", got, want)
		}
	}
}
