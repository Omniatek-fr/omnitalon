package instance

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// hold locks a file of dir. The file stays: removing it would let two programs lock two files of the same name.
func hold(dir string) (free func(), err error) {
	file, err := os.OpenFile(filepath.Join(dir, lockName), os.O_CREATE|os.O_RDWR, 0o600) // closed in the programs we start
	if err != nil {
		return nil, err
	}
	for {
		err = unix.Flock(int(file.Fd()), unix.LOCK_EX|unix.LOCK_NB)
		if err != unix.EINTR {
			break
		}
	}
	if err != nil {
		file.Close()
		if err == unix.EWOULDBLOCK {
			return nil, errHeld
		}
		return nil, fmt.Errorf("lock %s: %w", file.Name(), err)
	}
	return func() { file.Close() }, nil
}

// OpenBrowser opens a web address in the browser of the user. After an error, the caller shows the address.
func OpenBrowser(url string) error {
	if err := checkURL(url); err != nil {
		return err
	}
	cmd := exec.Command("xdg-open", url)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} // Ctrl-C in our terminal must not close the browser
	if err := cmd.Start(); err != nil {
		return err
	}
	ended := make(chan error, 1)
	go func() { ended <- cmd.Wait() }()
	select {
	case err := <-ended:
		return err
	case <-time.After(3 * time.Second): // it is the browser itself, and lasts as long as it
		return nil
	}
}

// KeepAwake prevents the sleep of the PC until release is called or the program ends. Without systemd, or without the
// right to do it, it returns an error: the trial goes on, and a sleep only interrupts it.
func KeepAwake() (release func(), err error) {
	// The lock lasts as long as cat, which ends when our side of its input closes, even if we are killed. The line proves
	// that the lock was granted.
	cmd := exec.Command("systemd-inhibit", "--what=idle:sleep", "--who=Omnitalon", "--why=Model trial", "--mode=block", "sh", "-c", "echo; exec cat")
	var said bytes.Buffer
	cmd.Stderr = &said
	cmd.WaitDelay = time.Second // it may have started a program that asks for a password
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	release = sync.OnceFunc(func() {
		in.Close()
		cmd.Wait()
	})
	granted := make(chan error, 1)
	go func() {
		_, err := out.Read(make([]byte, 1))
		granted <- err
	}()
	select {
	case err = <-granted:
	case <-time.After(5 * time.Second): // it waits for a password that nobody types
		cmd.Process.Kill()
		err = errors.New("no answer")
	}
	if err != nil {
		release()
		return nil, fmt.Errorf("systemd-inhibit: %w: %s", err, bytes.TrimSpace(said.Bytes()))
	}
	return release, nil
}
