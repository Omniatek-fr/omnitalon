package instance

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// command puts a shell script in the place of a program of the system.
func command(t *testing.T, name, script string) (dir string) {
	t.Helper()
	dir = t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	return dir
}

func TestDataDir(t *testing.T) {
	t.Setenv("HOME", "/home/someone")
	for xdg, want := range map[string]string{"": "/home/someone/.local/share/omnitalon", "relative": "/home/someone/.local/share/omnitalon", "/data": "/data/omnitalon"} {
		t.Setenv("XDG_DATA_HOME", xdg)
		if dir, err := DataDir(); err != nil || dir != want {
			t.Errorf("XDG_DATA_HOME=%q: %q %v", xdg, dir, err)
		}
	}
}

func TestOpenBrowser(t *testing.T) {
	dir := command(t, "xdg-open", `echo "$1" > "$0.arg"`)
	const url = "http://127.0.0.1:21100/#t=ABC"
	if err := OpenBrowser(url); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "xdg-open.arg")); strings.TrimSpace(string(got)) != url {
		t.Errorf("opened %q", got)
	}
	for _, url := range []string{"/usr/bin/true", "--help", "file:///etc/passwd"} {
		if OpenBrowser(url) == nil {
			t.Errorf("%s was opened", url)
		}
	}
	command(t, "xdg-open", "exit 3")
	if OpenBrowser(url) == nil {
		t.Error("no browser: the caller has to know")
	}
}

func TestKeepAwake(t *testing.T) {
	dir := command(t, "systemd-inhibit", `echo $$ > "$0.pid"
while [ "${1#--}" != "$1" ]; do shift; done
exec "$@"`)
	release, err := KeepAwake()
	if err != nil {
		t.Fatal(err)
	}
	var pid int
	raw, _ := os.ReadFile(filepath.Join(dir, "systemd-inhibit.pid"))
	for _, c := range strings.TrimSpace(string(raw)) {
		pid = pid*10 + int(c-'0')
	}
	if pid == 0 || syscall.Kill(pid, 0) != nil {
		t.Fatalf("process %d is not there", pid)
	}
	release()
	release()
	if syscall.Kill(pid, 0) == nil {
		t.Error("the PC is still kept awake")
	}

	command(t, "systemd-inhibit", "echo 'Failed to inhibit: Access denied' >&2; exit 1")
	begin := time.Now()
	if _, err := KeepAwake(); err == nil || !strings.Contains(err.Error(), "Access denied") {
		t.Errorf("refused by the system: %v", err)
	}
	if time.Since(begin) > 3*time.Second {
		t.Error("the refusal took too long")
	}
}
