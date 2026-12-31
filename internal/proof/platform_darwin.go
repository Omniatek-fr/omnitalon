package proof

import (
	"fmt"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

func systemName() string {
	version, _ := unix.Sysctl("kern.osproductversion")
	return "macOS " + version
}

func cpuName() string {
	name, err := unix.Sysctl("machdep.cpu.brand_string")
	if err != nil {
		name = "processeur inconnu"
	}
	threads, _ := unix.SysctlUint32("hw.logicalcpu")
	return fmt.Sprintf("%s, %d fils", name, threads)
}

// process is a child of this program: its number and its start time tell it from another one that reuses the number.
type process struct {
	PID     int
	Started uint64
	Name    string
}

func (p process) key() string    { return fmt.Sprintf("%d/%d", p.PID, p.Started) }
func (p process) String() string { return fmt.Sprintf("%d %s", p.PID, p.Name) }

// childProcesses lists the processes whose parent is this one.
func childProcesses() ([]process, error) {
	all, err := unix.SysctlKinfoProcSlice("kern.proc.all")
	if err != nil {
		return nil, fmt.Errorf("kern.proc.all : %w", err)
	}
	var out []process
	for _, k := range all {
		if int(k.Eproc.Ppid) == os.Getpid() {
			out = append(out, process{int(k.Proc.P_pid), uint64(k.Proc.P_starttime.Nano()), unix.ByteSliceToString(k.Proc.P_comm[:])})
		}
	}
	return out, nil
}

// userFolders are the Desktop and the Documents: the Finder translates their names, the disk does not. macOS may ask the user
// before a program lists them.
func userFolders(home string) []rootSpec {
	var out []rootSpec
	for _, name := range []string{"Desktop", "Documents"} {
		out = append(out, rootSpec{Name: name, Path: filepath.Join(home, name)})
	}
	return out
}

// engineUnsupported: the application asks for the same version of macOS as the pinned llama.cpp.
func engineUnsupported() string { return "" }
