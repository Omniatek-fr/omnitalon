package llamacpp

import (
	"os/exec"
	"syscall"

	"golang.org/x/sys/unix"
)

// tieBefore: the kernel kills the engine if the thread that started it disappears (so if the program is killed). Its own
// process group lets us stop its descendants too.
func tieBefore(cmd *exec.Cmd) (untie func(), err error) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL, Setpgid: true}
	return func() {}, nil
}

func tieAfter(cmd *exec.Cmd) error { return nil }

// reap waits for the end of the engine, kills what is left of its group, then releases its number. In this order, the number
// cannot designate the group of another program.
func reap(s *Server) {
	pid := s.cmd.Process.Pid
	err := unix.EINTR
	for err == unix.EINTR {
		err, _ = unix.Waitid(unix.P_PID, pid, nil, unix.WEXITED|unix.WNOWAIT, nil).(syscall.Errno)
	}
	s.mu.Lock()
	if err == 0 {
		syscall.Kill(-pid, syscall.SIGKILL)
	}
	s.reaped = true
	s.mu.Unlock()
	s.cmd.Wait()
}

func treeOf(s *Server) (kill func() error, release func()) {
	return func() error {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.reaped {
			return nil // reap has already killed the group
		}
		return syscall.Kill(-s.cmd.Process.Pid, syscall.SIGKILL)
	}, nil
}
