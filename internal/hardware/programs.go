package hardware

import (
	"cmp"
	"slices"
	"strings"
)

// process is one process using a card.
type process struct {
	PID     int
	Name    string
	UsedMiB int // -1 when the driver does not say
}

const (
	maxPrograms   = 8
	minProgramMiB = 64 // every window takes a little: below this a program is not worth naming
)

// modelServers are parts of the names of the programs that hold models.
var modelServers = []string{"llama", "python", "vllm", "lm studio", "lmstudio", "koboldcpp", "text-generation", "gpt4all"}

func isServer(name string) bool {
	low := strings.ToLower(name)
	return slices.ContainsFunc(modelServers, func(s string) bool { return strings.Contains(low, s) })
}

// partOfWindows are processes nobody can close.
var partOfWindows = []string{"dwm.exe", "csrss.exe", "system"}

// programs groups the processes by name: at most eight, model servers first, then the biggest.
func programs(procs []process) []Program {
	out := []Program{}
	for _, p := range procs {
		low := strings.ToLower(p.Name)
		if low == "" || strings.HasPrefix(low, "[") || slices.Contains(partOfWindows, low) { // "[Insufficient Permissions]"
			continue
		}
		i := slices.IndexFunc(out, func(o Program) bool { return strings.EqualFold(o.Name, p.Name) })
		switch {
		case i < 0:
			out = append(out, Program{Name: p.Name, UsedMiB: p.UsedMiB})
		case out[i].UsedMiB < 0:
			out[i].UsedMiB = p.UsedMiB
		case p.UsedMiB > 0:
			out[i].UsedMiB += p.UsedMiB
		}
	}
	out = slices.DeleteFunc(out, func(p Program) bool { return p.UsedMiB >= 0 && p.UsedMiB < minProgramMiB })
	slices.SortStableFunc(out, func(a, b Program) int {
		if sa, sb := isServer(a.Name), isServer(b.Name); sa != sb {
			if sa {
				return -1
			}
			return 1
		}
		return cmp.Compare(b.UsedMiB, a.UsedMiB)
	})
	return out[:min(len(out), maxPrograms)]
}

// PublicName hides the name of a program in a text that leaves the PC, unless it is a known model server.
func PublicName(name string) string {
	if isServer(name) || strings.HasPrefix(name, "[") || slices.Contains(partOfWindows, strings.ToLower(name)) {
		return name
	}
	return "(another program)"
}
