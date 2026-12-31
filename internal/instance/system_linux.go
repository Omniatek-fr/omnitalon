package instance

import (
	"bytes"
	"errors"
	"fmt"
	"os/exec"
	"sync"
	"time"
)

const opener = "xdg-open"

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
