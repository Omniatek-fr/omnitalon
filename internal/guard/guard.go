//go:build !windows

// Package guard ends what the program started when the program is killed, on a system whose kernel does not do it (macOS).
//
// The guard is the program itself, started with a hidden command. It leads a process group, and what it watches starts inside
// that group: there is no moment without a guard, and nobody has to remember a process number that the system could give to
// another program. It blocks on a pipe that only the program holds. The kernel closes the pipe however the program ends, and the
// guard then kills its whole group, itself included.
package guard

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"syscall"
	"time"
)

const (
	// Command is the hidden command of the program that runs Main.
	Command = "guard"

	guardEnv     = "OMNITALON_GUARD"
	ready        = "guarding\n"
	readyTimeout = 30 * time.Second // macOS may examine a new program before it runs
)

// Start returns once a guard watches. What it must guard starts with Join(group). end kills what is left in the group and
// releases its number: until then, no other program can have it. A test binary that gets here must run Main in its TestMain.
func Start() (group int, end func(), err error) {
	if os.Getenv(guardEnv) != "" {
		return 0, nil, errors.New("a guard cannot start another one") // a program that forgot Main would fork forever
	}
	exe, err := os.Executable()
	if err != nil {
		return 0, nil, err
	}
	cmd := exec.Command(exe, Command)
	cmd.Env = []string{guardEnv + "=1"}
	// A group of its own: the Ctrl-C of the terminal does not reach it. A session of its own would keep the engine out of the
	// group, because the system refuses to join the group of another session.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	alive, err := cmd.StdinPipe()
	if err != nil {
		return 0, nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return 0, nil, err
	}
	if err := cmd.Start(); err != nil {
		return 0, nil, fmt.Errorf("guard: %w", err)
	}
	late := time.AfterFunc(readyTimeout, func() { cmd.Process.Kill() })
	said := make([]byte, len(ready))
	_, err = io.ReadFull(out, said)
	late.Stop()
	if string(said) != ready {
		cmd.Process.Kill()
		return 0, nil, fmt.Errorf("the guard does not answer: %q, %v, %v", said, err, cmd.Wait())
	}
	group = cmd.Process.Pid
	return group, func() {
		Kill(group)
		alive.Close()
		cmd.Wait()
	}, nil
}

// Join makes a program start inside the group of a guard. The start fails when the guard is gone.
func Join(group int) *syscall.SysProcAttr { return &syscall.SysProcAttr{Setpgid: true, Pgid: group} }

// Kill kills the group and its guard. It must not be called after end.
func Kill(group int) error {
	err := syscall.Kill(-group, syscall.SIGKILL)
	if err == syscall.EPERM { // what macOS answers when every program of the group has already ended
		return nil
	}
	return err
}

// Main is the body of the hidden command. It returns only when it was not started by Start.
func Main() int {
	if os.Getenv(guardEnv) == "" || syscall.Getpgrp() != os.Getpid() {
		return 2 // the group may be the one of the terminal
	}
	signal.Ignore(syscall.SIGHUP, syscall.SIGINT, syscall.SIGQUIT, syscall.SIGTERM) // only the end of the program counts
	if _, err := os.Stdout.WriteString(ready); err == nil {
		io.Copy(io.Discard, os.Stdin) // nothing ever comes: it returns when the program ends
	}
	syscall.Kill(0, syscall.SIGKILL)
	return 1
}
