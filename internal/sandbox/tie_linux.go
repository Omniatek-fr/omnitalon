package sandbox

import (
	"fmt"
	"os/exec"
	"syscall"
)

// tieBefore: the kernel kills the child when the thread that started it ends, so when the parent is killed. Its own
// process group keeps it away from the Ctrl-C of the terminal and lets the parent kill its descendants too.
func tieBefore(cmd *exec.Cmd) (untie func(), err error) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL, Setpgid: true}
	return func() {}, nil
}

// tieAfter returns the function that kills the child.
func tieAfter(cmd *exec.Cmd) (kill func() error, err error) {
	pid := cmd.Process.Pid
	return func() error { return syscall.Kill(-pid, syscall.SIGKILL) }, nil
}

// limitChild is called by the child on itself, before it runs anything. The guest has its own limit, but it can also make
// the host allocate, for example by opening files. A crash must not leave a dump of a gigabyte either.
func limitChild() error {
	for resource, value := range map[int]uint64{syscall.RLIMIT_DATA: childMemory, syscall.RLIMIT_CORE: 0} {
		var limit syscall.Rlimit
		if err := syscall.Getrlimit(resource, &limit); err != nil {
			return fmt.Errorf("getrlimit: %w", err)
		}
		limit.Max = min(limit.Max, value)
		limit.Cur = limit.Max
		if err := syscall.Setrlimit(resource, &limit); err != nil {
			return fmt.Errorf("setrlimit: %w", err)
		}
	}
	return nil
}
