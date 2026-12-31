//go:build !windows

package llamacpp

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func gone(pid int) bool {
	for range 40 {
		if st, err := exec.Command("ps", "-o", "stat=", "-p", strconv.Itoa(pid)).Output(); err != nil || strings.HasPrefix(string(st), "Z") {
			return true
		}
		time.Sleep(50 * time.Millisecond)
	}
	syscall.Kill(pid, syscall.SIGKILL)
	return false
}

// A launcher that ends before what it started leaves nothing behind.
func TestDescendantsDieWithADeadLauncher(t *testing.T) {
	d := t.TempDir()
	child := filepath.Join(d, "pid")
	bin := filepath.Join(d, "lanceur.sh")
	os.WriteFile(bin, []byte("#!/bin/sh\nsleep 60 &\necho $! > "+child+"\nexit 5\n"), 0o755)
	port, _ := FreePort()
	if _, err := StartCommand(context.Background(), Command{Bin: bin, LogPath: filepath.Join(d, "log"), ReadyPath: "/health", Port: port}); err == nil {
		t.Fatal("start accepted")
	}
	b, _ := os.ReadFile(child)
	pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil {
		t.Fatal(err)
	}
	if !gone(pid) {
		t.Fatal("the program started by the launcher is still running")
	}
}

// A launcher that starts another (a script that starts another): stopping during the preparation cuts both.
func TestStopDuringStartKillsTheWholeTree(t *testing.T) {
	d := t.TempDir()
	child := filepath.Join(d, "pid")
	bin := filepath.Join(d, "lanceur.sh")
	os.WriteFile(bin, []byte("#!/bin/sh\nsleep 60 &\necho $! > "+child+"\nwait\n"), 0o755)
	port, _ := FreePort()
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		for i := 0; i < 100; i++ {
			if b, err := os.ReadFile(child); err == nil && len(b) > 1 {
				break
			}
			time.Sleep(50 * time.Millisecond)
		}
		cancel()
	}()
	if _, err := StartCommand(ctx, Command{Bin: bin, LogPath: filepath.Join(d, "log"), ReadyPath: "/v1/models", Port: port}); err == nil {
		t.Fatal("start accepted")
	}
	b, _ := os.ReadFile(child)
	pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil {
		t.Fatal(err)
	}
	if !gone(pid) {
		t.Fatal("the program started by the launcher is still running")
	}
}
