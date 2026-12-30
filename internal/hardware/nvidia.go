package hardware

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const smiTimeout = 15 * time.Second

// runSMI starts nvidia-smi, the tool that comes with the NVIDIA driver. It is a variable for the tests.
var runSMI = func(ctx context.Context, args ...string) (string, error) {
	path, err := smiPath()
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(ctx, smiTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.WaitDelay = time.Second
	NoWindow(cmd)
	out, err := cmd.Output()
	if e, ok := errors.AsType[*exec.ExitError](err); ok && len(e.Stderr) > 0 {
		err = fmt.Errorf("%w: %s", err, e.Stderr)
	}
	return string(out), err
}

// smiPath finds nvidia-smi where the driver puts it, then on the PATH.
func smiPath() (string, error) {
	for _, p := range smiFolders() {
		if fi, err := os.Stat(p); err == nil && fi.Mode().IsRegular() {
			return p, nil
		}
	}
	return exec.LookPath("nvidia-smi")
}

const smiFields = "pci.bus_id,name,memory.total,memory.free,utilization.gpu,temperature.gpu,driver_version"

func smiCards(ctx context.Context, t trace) (cards []Card, driver string) {
	out, err := runSMI(ctx, "--query-gpu="+smiFields, "--format=csv,noheader,nounits")
	t("nvidia-smi cards ("+smiFields+")", out, err)
	return parseSMI(out) // one card that fails gives an error, and the other cards
}

// parseSMI reads one line per card. A line of another shape is an error message, left out.
func parseSMI(csv string) (cards []Card, driver string) {
	for line := range strings.Lines(csv) {
		f := strings.Split(strings.TrimSpace(line), ",")
		n := len(f)
		if n < 7 {
			continue
		}
		for i := range f {
			f[i] = strings.TrimSpace(f[i])
		}
		id, ok := pciID(f[0])
		if !ok {
			continue
		}
		cards = append(cards, Card{ID: id, Name: strings.Join(f[1:n-5], ", "), Vendor: "nvidia", Kind: Dedicated, Source: "nvidia-smi",
			TotalMiB: number(f[n-5]), FreeMiB: number(f[n-4]), UtilPct: number(f[n-3]), TempC: number(f[n-2])})
		if driver == "" && !strings.HasPrefix(f[n-1], "[") {
			driver = f[n-1]
		}
	}
	return cards, driver
}

// number reads a value of nvidia-smi: "[N/A]" is -1.
func number(s string) int {
	n, err := strconv.Atoi(s)
	if err != nil || n < 0 {
		return -1
	}
	return n
}

var pciAddress = regexp.MustCompile(`^([0-9a-f]{4,8}):([0-9a-f]{2}:[0-9a-f]{2}\.[0-7])$`)

// pciID turns "00000000:0A:00.0" into "0000:0a:00.0", the form of Linux and of llama.cpp.
func pciID(s string) (string, bool) {
	m := pciAddress.FindStringSubmatch(strings.ToLower(s))
	if m == nil {
		return "", false
	}
	domain, err := strconv.ParseUint(m[1], 16, 32)
	return fmt.Sprintf("%04x:%s", domain, m[2]), err == nil
}

// Recent drivers write "CUDA UMD Version" in place of "CUDA Version".
var cudaVersion = regexp.MustCompile(`CUDA(?: UMD)? Version\s*:\s*(\d+\.\d+)`)

// smiCUDA reads the highest CUDA version the driver accepts, which only the header of the plain output gives.
func smiCUDA(ctx context.Context, t trace) string {
	out, err := runSMI(ctx)
	t("nvidia-smi header", smiHeader(out), err)
	if m := cudaVersion.FindStringSubmatch(out); m != nil {
		return m[1]
	}
	return ""
}

// smiHeader keeps the lines above the table of cards: the end of the output lists the user's programs.
func smiHeader(out string) string {
	head := ""
	for line := range strings.Lines(out) {
		if strings.HasPrefix(line, "|=") || strings.Contains(line, "Processes:") {
			break
		}
		head += line
	}
	return head
}

func smiApps(ctx context.Context, t trace) []process {
	out, err := runSMI(ctx, "--query-compute-apps=pid,process_name,used_memory", "--format=csv,noheader,nounits")
	apps := parseApps(out)
	text := ""
	for _, a := range apps {
		text += fmt.Sprintf("%d, %s, %d MiB\n", a.PID, PublicName(a.Name), a.UsedMiB)
	}
	t("nvidia-smi programs", text, err)
	return apps
}

// arguments is where the arguments of a command line begin. " - " is not one: folders are called so.
var arguments = regexp.MustCompile(` (?:--?[A-Za-z]|/)`)

// parseApps reads one line per process. A process on two cards has two lines.
func parseApps(csv string) []process {
	var out []process
	for line := range strings.Lines(csv) {
		f := strings.Split(strings.TrimSpace(line), ",")
		if len(f) < 3 {
			continue
		}
		pid, err := strconv.Atoi(strings.TrimSpace(f[0]))
		if err != nil {
			continue
		}
		name := strings.TrimSpace(strings.Join(f[1:len(f)-1], ","))
		// On Linux a program may give its whole command line, whose end is private. Windows gives only the path.
		if at := arguments.FindStringIndex(name); at != nil && !strings.Contains(name, `\`) {
			name = name[:at[0]]
		}
		if i := strings.LastIndexAny(name, `\/`); i >= 0 {
			name = name[i+1:]
		}
		out = append(out, process{PID: pid, Name: name, UsedMiB: number(strings.TrimSpace(f[len(f)-1]))})
	}
	return out
}
