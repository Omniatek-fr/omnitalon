package llamacpp

import (
	"fmt"
	"os/exec"
	"sync"
	"syscall"
	"unsafe"
)

// On Windows the server is placed in a Job Object whose closing kills its processes.
// Windows closes this Job when the program ends, even abruptly: no orphan server keeps the card memory.

const (
	jobObjectExtendedLimitInformation = 9
	jobObjectLimitKillOnJobClose      = 0x2000
	processSetQuota                   = 0x0100
	processTerminate                  = 0x0001

	// createNoWindow keeps every program we start (the server, --help, --version, --list-devices) from opening a console window.
	createNoWindow = 0x08000000
)

type jobBasicLimits struct {
	PerProcessUserTimeLimit int64
	PerJobUserTimeLimit     int64
	LimitFlags              uint32
	MinimumWorkingSetSize   uintptr
	MaximumWorkingSetSize   uintptr
	ActiveProcessLimit      uint32
	Affinity                uintptr
	PriorityClass           uint32
	SchedulingClass         uint32
}

type jobExtendedLimits struct {
	Basic                 jobBasicLimits
	IoInfo                [6]uint64
	ProcessMemoryLimit    uintptr
	JobMemoryLimit        uintptr
	PeakProcessMemoryUsed uintptr
	PeakJobMemoryUsed     uintptr
}

var (
	kernel32      = syscall.NewLazyDLL("kernel32.dll")
	procCreateJob = kernel32.NewProc("CreateJobObjectW")
	procSetJob    = kernel32.NewProc("SetInformationJobObject")
	procAssignJob = kernel32.NewProc("AssignProcessToJobObject")
	procKillJob   = kernel32.NewProc("TerminateJobObject")
	jobOnce       sync.Once
	jobHandle     uintptr
	jobErr        error
)

func killOnCloseJob() (uintptr, error) {
	jobOnce.Do(func() {
		h, _, e := procCreateJob.Call(0, 0)
		if h == 0 {
			jobErr = fmt.Errorf("CreateJobObject : %v", e)
			return
		}
		info := jobExtendedLimits{Basic: jobBasicLimits{LimitFlags: jobObjectLimitKillOnJobClose}}
		if r, _, e := procSetJob.Call(h, jobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&info)), unsafe.Sizeof(info)); r == 0 {
			jobErr = fmt.Errorf("SetInformationJobObject : %v", e)
			return
		}
		jobHandle = h // kept open for the whole life of the program
	})
	return jobHandle, jobErr
}

func tieBefore(cmd *exec.Cmd) (untie func(), err error) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: createNoWindow}
	return func() {}, nil
}

// tieAfter and treeOf look the engine up by its number: they are called before reap, while Go keeps the program open and
// Windows cannot give that number to another.
func tieAfter(cmd *exec.Cmd) error {
	job, err := killOnCloseJob()
	if err != nil {
		return err
	}
	h, err := syscall.OpenProcess(processSetQuota|processTerminate|syscall.SYNCHRONIZE, false, uint32(cmd.Process.Pid))
	if err != nil {
		return fmt.Errorf("OpenProcess : %v", err)
	}
	defer syscall.CloseHandle(h)
	if r, _, e := procAssignJob.Call(job, uintptr(h)); r == 0 {
		// Windows also refuses a program that has already ended: there is nothing left to tie, and its exit code will say why.
		if event, _ := syscall.WaitForSingleObject(h, 1000); event == syscall.WAIT_OBJECT_0 {
			return nil
		}
		return fmt.Errorf("AssignProcessToJobObject : %v", e)
	}
	return nil
}

// reap waits for the end of the engine. Its descendants are killed by their Job, which never designates another program.
func reap(s *Server) { s.cmd.Wait() }

// treeOf places the engine in a Job of its own, besides the one of the program (Windows 8 and later): closing it kills its
// descendants too. kill is nil when Windows refuses: the engine alone will be killed. release closes the handle of the Job.
func treeOf(s *Server) (kill func() error, release func()) {
	own, _, _ := procCreateJob.Call(0, 0)
	if own == 0 {
		return nil, nil
	}
	h, err := syscall.OpenProcess(processSetQuota|processTerminate, false, uint32(s.cmd.Process.Pid))
	if err != nil {
		syscall.CloseHandle(syscall.Handle(own))
		return nil, nil
	}
	defer syscall.CloseHandle(h)
	if r, _, _ := procAssignJob.Call(own, uintptr(h)); r == 0 {
		syscall.CloseHandle(syscall.Handle(own))
		return nil, nil
	}
	var mu sync.Mutex
	closed := false
	kill = func() error {
		mu.Lock()
		defer mu.Unlock()
		if closed {
			return fmt.Errorf("Job already closed")
		}
		if r, _, e := procKillJob.Call(own, 1); r == 0 {
			return fmt.Errorf("TerminateJobObject : %v", e)
		}
		return nil
	}
	release = func() {
		mu.Lock()
		defer mu.Unlock()
		if !closed {
			closed = true
			syscall.CloseHandle(syscall.Handle(own))
		}
	}
	return kill, release
}
