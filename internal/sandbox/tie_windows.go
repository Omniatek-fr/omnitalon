package sandbox

import (
	"fmt"
	"os/exec"
	"syscall"
	"unsafe"
)

// Each child has its own Job Object. Windows closes the handle of the Job when the parent ends, even if it is killed,
// and closing it kills the child: no orphan is left.

const (
	jobObjectExtendedLimitInformation = 9
	jobObjectLimitActiveProcess       = 0x0008
	jobObjectLimitJobMemory           = 0x0200
	jobObjectLimitKillOnJobClose      = 0x2000
	processSetQuota                   = 0x0100
	processTerminate                  = 0x0001
	createNoWindow                    = 0x08000000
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
)

func tieBefore(cmd *exec.Cmd) (untie func(), err error) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: createNoWindow}
	return func() {}, nil
}

// tieAfter puts the child in its Job and returns the function that kills it.
func tieAfter(cmd *exec.Cmd) (kill func() error, err error) {
	handle, _, e := procCreateJob.Call(0, 0)
	if handle == 0 {
		return nil, fmt.Errorf("CreateJobObject: %w", e)
	}
	closeJob := func() error {
		if err := syscall.CloseHandle(syscall.Handle(handle)); err != nil {
			return fmt.Errorf("CloseHandle: %w", err)
		}
		return nil
	}
	defer func() {
		if err != nil {
			closeJob()
		}
	}()

	limits := jobExtendedLimits{
		Basic: jobBasicLimits{
			LimitFlags:         jobObjectLimitKillOnJobClose | jobObjectLimitJobMemory | jobObjectLimitActiveProcess,
			ActiveProcessLimit: 1, // the child starts nothing
		},
		JobMemoryLimit: childMemory,
	}
	if r, _, e := procSetJob.Call(handle, jobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&limits)), unsafe.Sizeof(limits)); r == 0 {
		return nil, fmt.Errorf("SetInformationJobObject: %w", e)
	}
	child, err := syscall.OpenProcess(processSetQuota|processTerminate, false, uint32(cmd.Process.Pid))
	if err != nil {
		return nil, fmt.Errorf("OpenProcess: %w", err)
	}
	defer syscall.CloseHandle(child)
	if r, _, e := procAssignJob.Call(handle, uintptr(child)); r == 0 {
		return nil, fmt.Errorf("AssignProcessToJobObject: %w", e)
	}
	return closeJob, nil
}

// limitChild has nothing to do: the Job already limits the child.
func limitChild() error { return nil }
