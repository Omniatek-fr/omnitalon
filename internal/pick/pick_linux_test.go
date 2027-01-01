package pick

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fake puts a program in place of the real ones. It writes its arguments in the file that is returned, then runs body.
func fake(t *testing.T, name, body string) (said string) {
	dir := t.TempDir()
	said = filepath.Join(dir, "args")
	if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\nprintf '%s\\n' \"$@\" > '"+said+"'\n"+body+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":/bin:/usr/bin")
	t.Setenv("DISPLAY", ":99")
	list := dialogs
	dialogs = []string{name}
	t.Cleanup(func() { dialogs = list })
	return said
}

func TestPrograms(t *testing.T) {
	start := t.TempDir()
	for _, c := range []struct{ program, what, body, path, want string }{
		{"zenity", Folder, "echo '/mnt/été  2/'", "/mnt/été  2/", "--file-selection\n--title=-Où ?\n--filename=" + start + "/\n--directory\n"},
		{"zenity", Model, "echo /a.gguf", "/a.gguf", "--file-selection\n--title=-Où ?\n--filename=" + start + "/\n--file-filter=GGUF (*.gguf) | *.gguf\n"},
		{"kdialog", Folder, "echo /b", "/b", "--title\n-Où ?\n--getexistingdirectory\n" + start + "/\n"},
		{"kdialog", Model, "echo /b.gguf", "/b.gguf", "--title\n-Où ?\n--getopenfilename\n" + start + "/\nGGUF (*.gguf)\n"},
		{"zenity", Folder, "echo 'Gtk-WARNING: theme' >&2; exit 1", "", ""}, // canceled
	} {
		said := fake(t, c.program, c.body)
		path, err := Open(context.Background(), c.what, filepath.Join(start, "not", "yet"), "-Où ?")
		args, _ := os.ReadFile(said)
		if err != nil || path != c.path || c.want != "" && string(args) != c.want {
			t.Errorf("%s %s: %q, %v, asked %q", c.program, c.what, path, err, args)
		}
	}
	fake(t, "zenity", "echo 'Gtk-WARNING: cannot open display: :99' >&2; exit 1")
	if _, err := Open(context.Background(), Folder, "", ""); err == nil || !strings.Contains(err.Error(), "display") {
		t.Errorf("a screen that is not there is not the choice of the user: %v", err)
	}
}

func TestCan(t *testing.T) {
	fake(t, "zenity", "")
	if !Can() {
		t.Error("zenity is there")
	}
	t.Setenv("DISPLAY", "")
	t.Setenv("WAYLAND_DISPLAY", "")
	if Can() {
		t.Error("no graphical session")
	}
	t.Setenv("DISPLAY", ":99")
	t.Setenv("PATH", t.TempDir())
	if Can() {
		t.Error("no program")
	}
}

func TestTheEndClosesTheWindow(t *testing.T) {
	fake(t, "zenity", "exec sleep 30")
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	begin := time.Now()
	if path, err := Open(ctx, Folder, "", ""); path != "" || !errors.Is(err, context.DeadlineExceeded) || time.Since(begin) > 5*time.Second {
		t.Errorf("%q, %v after %v", path, err, time.Since(begin))
	}
}
