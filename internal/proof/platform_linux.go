package proof

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/Omniatek-fr/omnitalon/internal/engine"
)

func systemName() string {
	data, _ := os.ReadFile("/etc/os-release")
	for _, line := range strings.Split(string(data), "\n") {
		if v, ok := strings.CutPrefix(line, "PRETTY_NAME="); ok {
			return strings.Trim(v, `"`)
		}
	}
	return "Linux"
}

func cpuName() string {
	data, _ := os.ReadFile("/proc/cpuinfo")
	threads := 0
	name := "processeur inconnu"
	for _, line := range strings.Split(string(data), "\n") {
		if k, v, ok := strings.Cut(line, ":"); ok {
			switch strings.TrimSpace(k) {
			case "model name":
				name = strings.TrimSpace(v)
			case "processor":
				threads++
			}
		}
	}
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
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil, err
	}
	var out []process
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		data, err := os.ReadFile("/proc/" + e.Name() + "/stat")
		if err != nil {
			continue // gone
		}
		// pid (name) state ppid ...: the name may hold spaces and parentheses.
		text := string(data)
		open, closing := strings.Index(text, "("), strings.LastIndex(text, ")")
		if open < 0 || closing < open {
			continue
		}
		fields := strings.Fields(text[closing+1:])
		if len(fields) > 19 && fields[1] == strconv.Itoa(os.Getpid()) {
			started, _ := strconv.ParseUint(fields[19], 10, 64)
			out = append(out, process{pid, started, text[open+1:closing] + " (état " + fields[0] + ")"})
		}
	}
	return out, nil
}

// userFolders are the Desktop and the Documents, when the home folder has them.
func userFolders(home string) []rootSpec {
	var out []rootSpec
	for _, name := range []string{"Desktop", "Bureau", "Documents"} {
		p := filepath.Join(home, name)
		if info, err := os.Stat(p); err == nil && info.IsDir() {
			out = append(out, rootSpec{Name: name, Path: p})
		}
	}
	return out
}

// engineUnsupported explains why the pinned llama.cpp (processor variant) cannot run here. It starts nothing when glibc
// is recent enough.
func engineUnsupported() string {
	f := engine.CheckGlibc(engine.CPU)
	if f == nil {
		return ""
	}
	return fmt.Sprintf("glibc %v trouvée, llama.cpp %s demande la %v", f.Params["found"], engine.Build, f.Params["need"])
}
