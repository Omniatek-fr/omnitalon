package instance

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync"

	"golang.org/x/sys/windows"
)

// hold locks a file of dir, for every session of this PC: a service, SSH and a second session of the user see the same lock.
// The mutex says to the installer, in the session of the user, that the program runs. It decides nothing here. The file stays,
// as on Linux.
func hold(dir string) (free func(), err error) {
	file, err := os.OpenFile(filepath.Join(dir, lockName), os.O_CREATE|os.O_RDWR, 0o600) // closed in the programs we start
	if err != nil {
		return nil, err
	}
	err = windows.LockFileEx(windows.Handle(file.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, new(windows.Overlapped))
	if err != nil {
		file.Close()
		if errors.Is(err, windows.ERROR_LOCK_VIOLATION) || errors.Is(err, windows.ERROR_IO_PENDING) {
			return nil, errHeld
		}
		return nil, fmt.Errorf("lock %s: %w", lockName, err)
	}
	var mutex windows.Handle
	if name, err := windows.UTF16PtrFromString(MutexName); err == nil {
		mutex, _ = windows.CreateMutex(nil, false, name) // it may exist: another data folder, or a start as an administrator
	}
	return func() {
		if mutex != 0 {
			windows.CloseHandle(mutex)
		}
		file.Close() // frees the lock
	}, nil
}

// OpenBrowser opens a web address in the browser of the user. After an error, the caller shows the address.
func OpenBrowser(url string) error {
	if err := checkURL(url); err != nil {
		return err
	}
	verb, err := windows.UTF16PtrFromString("open")
	if err != nil {
		return err
	}
	target, err := windows.UTF16PtrFromString(url)
	if err != nil {
		return err
	}
	if err := windows.ShellExecute(0, verb, target, nil, nil, windows.SW_SHOWNORMAL); err != nil {
		return fmt.Errorf("ShellExecute: %w", err)
	}
	return nil
}

var setThreadExecutionState = windows.NewLazySystemDLL("kernel32.dll").NewProc("SetThreadExecutionState")

const (
	esContinuous     = 0x80000000
	esSystemRequired = 0x00000001
)

// KeepAwake prevents the sleep of the PC until release is called or the program ends. The screen may turn off, and the user
// can still ask for sleep.
func KeepAwake() (release func(), err error) {
	done, ready := make(chan struct{}), make(chan error)
	go func() {
		// Windows ties the request to the thread that made it: this one waits for the end of the trial.
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		if previous, _, err := setThreadExecutionState.Call(esContinuous | esSystemRequired); previous == 0 {
			ready <- fmt.Errorf("SetThreadExecutionState: %w", err)
			return
		}
		ready <- nil
		<-done
		setThreadExecutionState.Call(esContinuous)
	}()
	if err := <-ready; err != nil {
		return nil, err
	}
	return sync.OnceFunc(func() { close(done) }), nil
}
