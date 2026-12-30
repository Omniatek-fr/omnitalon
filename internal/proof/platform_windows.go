package proof

import (
	"fmt"
	"os"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

func systemName() string {
	v := windows.RtlGetVersion()
	return fmt.Sprintf("Windows %d.%d build %d", v.MajorVersion, v.MinorVersion, v.BuildNumber)
}

func cpuName() string {
	return fmt.Sprintf("%s, %s fils", os.Getenv("PROCESSOR_IDENTIFIER"), os.Getenv("NUMBER_OF_PROCESSORS"))
}

// process is a child of this program: its number and its start time tell it from another one that reuses the number.
type process struct {
	PID     int
	Started uint64
	Name    string
}

func (p process) key() string    { return fmt.Sprintf("%d/%d", p.PID, p.Started) }
func (p process) String() string { return fmt.Sprintf("%d %s", p.PID, p.Name) }

// childProcesses lists the processes whose parent is this one. The system may give the program helpers of its own, a console
// host for instance: the caller compares with a list taken at the start.
func childProcesses() ([]process, error) {
	snap, err := syscall.CreateToolhelp32Snapshot(syscall.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil, fmt.Errorf("CreateToolhelp32Snapshot : %w", err)
	}
	defer syscall.CloseHandle(snap)
	entry := syscall.ProcessEntry32{}
	entry.Size = uint32(unsafe.Sizeof(entry))
	var out []process
	for err = syscall.Process32First(snap, &entry); err == nil; err = syscall.Process32Next(snap, &entry) {
		if int(entry.ParentProcessID) == os.Getpid() {
			out = append(out, process{int(entry.ProcessID), startTime(entry.ProcessID), syscall.UTF16ToString(entry.ExeFile[:])})
		}
	}
	if err != syscall.ERROR_NO_MORE_FILES {
		return out, fmt.Errorf("Process32Next : %w", err)
	}
	return out, nil
}

// startTime is the creation time of a process, 0 when it cannot be read.
func startTime(pid uint32) uint64 {
	const queryLimited = 0x1000
	h, err := syscall.OpenProcess(queryLimited, false, pid)
	if err != nil {
		return 0
	}
	defer syscall.CloseHandle(h)
	var created, exited, kernel, user syscall.Filetime
	if syscall.GetProcessTimes(h, &created, &exited, &kernel, &user) != nil {
		return 0
	}
	return uint64(created.HighDateTime)<<32 | uint64(created.LowDateTime)
}

// userFolders are the Desktop and the Documents where the system keeps them: OneDrive or another drive may hold them.
func userFolders(home string) []rootSpec {
	var out []rootSpec
	for _, f := range []struct {
		name string
		id   *windows.KNOWNFOLDERID
	}{{"Bureau", windows.FOLDERID_Desktop}, {"Documents", windows.FOLDERID_Documents}} {
		p, err := windows.KnownFolderPath(f.id, 0)
		out = append(out, rootSpec{Name: f.name, Path: p, Required: true, Err: err})
	}
	return out
}

// engineUnsupported: the Windows build of llama.cpp runs on every supported system.
func engineUnsupported() string { return "" }
