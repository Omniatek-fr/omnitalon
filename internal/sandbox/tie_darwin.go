package sandbox

import (
	"fmt"
	"os"
	"os/exec"
	"syscall"
	"time"
	"unsafe"

	"github.com/Omniatek-fr/omnitalon/internal/guard"
)

// tieBefore: macOS does not kill the child when its parent is killed, a guard does. The child cannot watch its parent by
// itself: compiled WebAssembly never stops for the scheduler of Go, and a collection of the garbage that waits for it blocks
// every other goroutine.
func tieBefore(cmd *exec.Cmd) (untie func(), err error) {
	group, end, err := guard.Start()
	if err != nil {
		return nil, err
	}
	cmd.SysProcAttr = guard.Join(group)
	return end, nil
}

// tieAfter returns the function that kills the child. It is called before the end of the guard, so the group is ours.
func tieAfter(cmd *exec.Cmd) (kill func() error, err error) {
	return func() error { return guard.Kill(cmd.SysProcAttr.Pgid) }, nil
}

const memoryEvery = 50 * time.Millisecond

// limitChild is called by the child on itself, before it runs anything. A crash must not leave a dump of a gigabyte.
//
// The guest has its own limit, but it can also make the host allocate. macOS compares RLIMIT_DATA and RLIMIT_AS with the whole
// address space, shared libraries and reservations of Go included, which is already larger than childMemory: the child
// watches what it really uses instead. The host allocates in Go, so the watch always gets its turn.
func limitChild() error {
	if err := syscall.Setrlimit(syscall.RLIMIT_CORE, &syscall.Rlimit{}); err != nil {
		return fmt.Errorf("setrlimit: %w", err)
	}
	go func() {
		for range time.Tick(memoryEvery) {
			if used := memoryUsed(); used > childMemory {
				fmt.Fprintf(os.Stderr, "mémoire du processus : %d Mio, limite %d\n", used>>20, childMemory>>20)
				os.Exit(1)
			}
		}
	}()
	return nil
}

// memoryUsed is the footprint of this process, compressed pages included: what Activity Monitor shows. The call is the one of
// proc_pid_rusage (xnu: libproc.c, proc_info_private.h), and the answer is struct rusage_info_v0 (sys/resource.h). Without it,
// the largest resident size is the closest value.
func memoryUsed() uint64 {
	const callPidRusage, flavorV0 = 9, 0
	var info struct {
		uuid                                                         [16]byte
		user, system, idleWakeups, wakeups, pageIns, wired, resident uint64
		footprint                                                    uint64
		started, ended                                               uint64
	}
	_, _, errno := syscall.Syscall6(syscall.SYS_PROC_INFO, callPidRusage, uintptr(os.Getpid()), flavorV0, 0, uintptr(unsafe.Pointer(&info)), 0)
	if errno == 0 {
		return info.footprint
	}
	var usage syscall.Rusage
	syscall.Getrusage(syscall.RUSAGE_SELF, &usage)
	return uint64(usage.Maxrss) // bytes, where Linux gives KiB
}
