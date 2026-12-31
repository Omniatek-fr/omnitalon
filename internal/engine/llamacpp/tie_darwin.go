package llamacpp

import (
	"os/exec"

	"github.com/Omniatek-fr/omnitalon/internal/guard"
)

// tieBefore: macOS does not kill the engine when the program disappears, a guard does. The engine starts inside its group,
// so its descendants belong to it too.
func tieBefore(cmd *exec.Cmd) (untie func(), err error) {
	group, end, err := guard.Start()
	if err != nil {
		return nil, err
	}
	cmd.SysProcAttr = guard.Join(group)
	return end, nil
}

func tieAfter(cmd *exec.Cmd) error { return nil }

// reap waits for the end of the engine. untie, called next, kills what is left of the group and releases its number: it is the
// one of the guard, which no other program can have before.
func reap(s *Server) {
	s.cmd.Wait()
	s.mu.Lock()
	s.reaped = true
	s.mu.Unlock()
}

func treeOf(s *Server) (kill func() error, release func()) {
	return func() error {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.reaped {
			return nil // untie kills the group
		}
		return guard.Kill(s.cmd.SysProcAttr.Pgid)
	}, nil
}
