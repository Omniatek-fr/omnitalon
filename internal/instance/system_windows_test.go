package instance

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"github.com/Omniatek-fr/omnitalon/internal/fault"
)

// A program of another session holds the folder, and its mutex is not visible here: only the lock of the file tells.
func TestOtherSession(t *testing.T) {
	dir := t.TempDir()
	file, err := os.OpenFile(filepath.Join(dir, lockName), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if err := windows.LockFileEx(windows.Handle(file.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK, 0, 1, 0, new(windows.Overlapped)); err != nil {
		t.Fatal(err)
	}
	state := filepath.Join(dir, stateName)
	if err := os.WriteFile(state, []byte(`{"address":"127.0.0.1:1","token":"t"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := acquire(dir); err == nil || fault.Of(err).Code != "instance.running" {
		t.Errorf("a second program: %v", err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	if err := Stop(ctx, dir); err == nil || fault.Of(err).Code != "instance.running" {
		t.Errorf("stop: %v", err)
	}
	if _, err := os.Stat(state); err != nil {
		t.Errorf("the state of the program that runs is gone: %v", err)
	}
	file.Close()
	lock, err := acquire(dir)
	if err != nil {
		t.Fatal(err)
	}
	lock.Release()
}

// The mutex is for the installer: it exists while a program runs, and decides nothing between two folders.
func TestMutex(t *testing.T) {
	name, _ := windows.UTF16PtrFromString(MutexName)
	open := func() bool {
		h, err := windows.OpenMutex(windows.SYNCHRONIZE, false, name)
		if err == nil {
			windows.CloseHandle(h)
		}
		return err == nil
	}
	if open() {
		t.Skip("Omnitalon runs on this PC")
	}
	one, err := acquire(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	two, err := acquire(t.TempDir())
	if err != nil {
		t.Fatalf("another folder: %v", err)
	}
	if one.Release(); !open() {
		t.Error("no mutex while a program runs")
	}
	if two.Release(); open() {
		t.Error("the mutex is still there")
	}
}
