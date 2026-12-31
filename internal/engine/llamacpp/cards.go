package llamacpp

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"
)

// noCoopMatName is the file next to llama-server that records that this Vulkan engine needs cooperative matrices turned off.
const noCoopMatName = ".omnitalon-no-coopmat"

// NoCoopMat tells whether the engine at bin has been marked as needing GGML_VK_DISABLE_COOPMAT=1.
func NoCoopMat(bin string) bool {
	_, err := os.Stat(filepath.Join(filepath.Dir(bin), noCoopMatName))
	return err == nil
}

// SetNoCoopMat marks the engine at bin: every later start, in this program or another, turns cooperative matrices off.
func SetNoCoopMat(bin string) error {
	return os.WriteFile(filepath.Join(filepath.Dir(bin), noCoopMatName), []byte("GGML_VK_DISABLE_COOPMAT=1\n"), 0o644)
}

// ClearNoCoopMat removes the mark of SetNoCoopMat.
func ClearNoCoopMat(bin string) error {
	err := os.Remove(filepath.Join(filepath.Dir(bin), noCoopMatName))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

// Env returns the environment added to llama.cpp. The cards carry the same numbers as in nvidia-smi. On Linux, the archive
// of the CUDA libraries is placed next to the engine, where it does not look for them: without them it ignores the cards
// and computes on the processor, without any error.
func Env(bin string) []string {
	out := []string{"CUDA_DEVICE_ORDER=PCI_BUS_ID"}
	if NoCoopMat(bin) {
		out = append(out, "GGML_VK_DISABLE_COOPMAT=1")
	}
	if runtime.GOOS != "linux" {
		return out
	}
	if dirs := libDirs(bin); len(dirs) > 0 {
		if old := os.Getenv("LD_LIBRARY_PATH"); old != "" {
			dirs = append(dirs, old)
		}
		out = append(out, "LD_LIBRARY_PATH="+strings.Join(dirs, ":"))
	}
	return out
}

// ServerEnv is the whole environment the engine bin is started with: that of the program, without the settings of
// llama.cpp and without anything that looks like a secret, plus Env.
func ServerEnv(bin string) []string { return serverEnv(Env(bin)) }

// serverEnv returns the environment of the program with the additions extra. The LLAMA_* variables (they would change the
// settings of the server) and those that look like a secret are not passed.
func serverEnv(extra []string) []string {
	out := []string{}
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		if !dropped(name) {
			out = append(out, kv)
		}
	}
	return append(out, extra...)
}

func dropped(name string) bool {
	n := strings.ToUpper(name)
	if strings.HasPrefix(n, "LLAMA_") || n == "HF_TOKEN" || n == "HUGGING_FACE_HUB_TOKEN" {
		return true
	}
	for _, suffix := range []string{"_TOKEN", "_KEY", "_SECRET", "_PASSWORD"} {
		if strings.HasSuffix(n, suffix) {
			return true
		}
	}
	return false
}

// libDirs lists the folders next to the engine that hold libraries (.so).
func libDirs(bin string) []string {
	root := filepath.Dir(filepath.Dir(bin))
	found, _ := fs.Glob(os.DirFS(root), "*/*.so*") // filepath.Glob would read the brackets of the path as a pattern
	out := []string{}
	for _, f := range found {
		if d := filepath.Dir(filepath.Join(root, f)); d != filepath.Dir(bin) && !slices.Contains(out, d) {
			out = append(out, d)
		}
	}
	return out
}

var device = regexp.MustCompile(`(?m)^\s*((?:CUDA|Vulkan|MTL|ROCm|SYCL)\d*):\s*(\S.*)$`)

// memory is the end of a line of --list-devices: "(12288 MiB, 11000 MiB free)".
var memory = regexp.MustCompile(`^(.*) \((\d+) MiB, (\d+) MiB free\)$`)

// Device is a card that the engine sees: name ("CUDA0", "Vulkan1", "MTL0"), description, and the memory it announces. On an
// integrated card the total adds every memory heap: it is shared memory, not memory of the card. -1: not announced.
type Device struct {
	Name, Description string
	TotalMiB, FreeMiB int
}

// ListDevices asks the engine for the cards it sees. ok is false when it did not answer the question.
func ListDevices(ctx context.Context, bin string) (devices []Device, ok bool) {
	out, err := run(ctx, bin, "--list-devices")
	if err != nil || !strings.Contains(out, "Available devices") {
		return nil, false
	}
	for _, m := range device.FindAllStringSubmatch(out, -1) {
		d := Device{Name: m[1], Description: strings.TrimSpace(m[2]), TotalMiB: -1, FreeMiB: -1}
		if mm := memory.FindStringSubmatch(d.Description); mm != nil {
			d.Description = mm[1]
			d.TotalMiB, _ = strconv.Atoi(mm[2])
			d.FreeMiB, _ = strconv.Atoi(mm[3])
		}
		devices = append(devices, d)
	}
	return devices, true
}

// Devices asks the engine for the cards it sees, as "name: description". ok is false when it did not answer the question.
func Devices(ctx context.Context, bin string) (names []string, ok bool) {
	devices, ok := ListDevices(ctx, bin)
	for _, d := range devices {
		names = append(names, d.Name+" : "+d.Description)
	}
	return names, ok
}

// usedLine is the line of the log that names a card the model will use. The description can hold parentheses: the
// last two groups anchor it. The "skipping device ... already using device" line does not end this way.
var usedLine = regexp.MustCompile(`(?m): using device (\S+) \((.*)\) \(([^()]*)\) - (\d+) MiB free[ \t\r]*$`)

// UsedDevice is a card of the line "using device" of the log.
type UsedDevice struct {
	Name, Description string
	PCIID             string // "0000:03:00.0"; "" when the engine does not know it
	FreeMiB           int    // free memory when the model was placed
}

// Used lists the cards that the engine chose, from its log. The log holds the line twice when --fit measures first: the
// last line of each card counts.
func Used(log string) []UsedDevice {
	var out []UsedDevice
	for _, m := range usedLine.FindAllStringSubmatch(log, -1) {
		free, _ := strconv.Atoi(m[4])
		d := UsedDevice{Name: m[1], Description: m[2], PCIID: PCIID(m[3]), FreeMiB: free}
		if i := slices.IndexFunc(out, func(o UsedDevice) bool { return o.Name == d.Name }); i >= 0 {
			out[i] = d
		} else {
			out = append(out, d)
		}
	}
	return out
}

var pciID = regexp.MustCompile(`^([0-9a-f]{4,8}):([0-9a-f]{2}):([0-9a-f]{2})\.([0-7])`)

// PCIID writes a PCI bus id the same way for every source: lower case, a domain of four digits ("0000:03:00.0").
// nvidia-smi gives "00000000:03:00.0", CUDA "0000:03:00.0" (and "-v1" after it for a virtual card), Vulkan the same
// without the suffix. "" for "unknown id" and anything else.
func PCIID(s string) string {
	m := pciID.FindStringSubmatch(strings.ToLower(strings.TrimSpace(s)))
	if m == nil {
		return ""
	}
	return fmt.Sprintf("%s:%s:%s.%s", m[1][len(m[1])-4:], m[2], m[3], m[4])
}

// OnCards tells whether a variant of llama.cpp computes on the cards.
func OnCards(backend string) bool {
	return strings.HasPrefix(backend, "cuda") || backend == "vulkan" || backend == "metal"
}

// Missing lists the libraries that the compute module cannot find (Linux), to say why it sees no card.
func Missing(ctx context.Context, bin string) []string {
	if runtime.GOOS != "linux" {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	out := []string{}
	libs, _ := fs.Glob(os.DirFS(filepath.Dir(bin)), "libggml-*.so")
	for _, n := range libs {
		if !strings.Contains(n, "cuda") && !strings.Contains(n, "vulkan") {
			continue
		}
		cmd := exec.CommandContext(ctx, "ldd", filepath.Join(filepath.Dir(bin), n))
		cmd.Env = ServerEnv(bin)
		b, _ := cmd.Output()
		out = append(out, missingLibs(string(b))...)
	}
	return out
}

func missingLibs(ldd string) []string {
	out := []string{}
	for _, l := range strings.Split(ldd, "\n") {
		if name, rest, ok := strings.Cut(strings.TrimSpace(l), " => "); ok && strings.HasPrefix(rest, "not found") && !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	return out
}

// Blind returns the reason why an engine that must compute on the cards sees none, "" when all is well or when the engine
// did not answer.
func Blind(ctx context.Context, bin, backend string) string {
	if !OnCards(backend) {
		return ""
	}
	names, ok := Devices(ctx, bin)
	if !ok || len(names) > 0 {
		return ""
	}
	why := "the engine sees no graphics card"
	if m := Missing(ctx, bin); len(m) > 0 {
		why += ": library not found: " + strings.Join(m, ", ")
	}
	return why
}

var modelBuffer = regexp.MustCompile(`\s(\S+) model buffer size =\s*([\d.]+) MiB`)

// loadMark begins the loading of the weights in the log. --fit writes the same lines for its dry run before it.
const loadMark = "load_tensors: loading model tensors"

// afterLoad returns the part of the log from the last loading of the weights.
func afterLoad(log string) string {
	if i := strings.LastIndex(log, loadMark); i >= 0 {
		return log[i:]
	}
	return log
}

// Placed reads in the log where the weights of the model were loaded: MiB per card, and on the processor. known is false
// when the log says nothing about it (another engine, an old version). Only these lines count to know whether a card
// served: the line "offloaded X/Y layers" is printed by a processor build too.
func Placed(log string) (cards map[string]float64, cpu float64, known bool) {
	cards = map[string]float64{}
	for _, m := range modelBuffer.FindAllStringSubmatch(afterLoad(log), -1) {
		v, err := strconv.ParseFloat(m[2], 64)
		if err != nil {
			continue
		}
		known = true
		// Metal names its memory by the way it was given: MTL0, MTL0_Mapped (the file itself, the usual one), MTL0_Private.
		n := strings.TrimSuffix(strings.TrimSuffix(m[1], "_Mapped"), "_Private")
		if device.MatchString(n + ": x") { // CUDA0, Vulkan1...; CPU, CPU_Mapped, CUDA_Host stay in memory
			cards[n] += v
		} else {
			cpu += v
		}
	}
	return cards, cpu, known
}

var offloaded = regexp.MustCompile(`load_tensors: offloaded (\d+)/(\d+) layers to GPU`)

// Offloaded reads "offloaded X/Y layers to GPU": the layers asked of the cards and the layers there are, the output layer
// included. ok is false when the log has no such line. A processor build prints it too: only Placed tells where the
// weights went.
func Offloaded(log string) (cardLayers, total int, ok bool) {
	m := offloaded.FindStringSubmatch(afterLoad(log))
	if m == nil {
		return 0, 0, false
	}
	cardLayers, _ = strconv.Atoi(m[1])
	total, _ = strconv.Atoi(m[2])
	return cardLayers, total, true
}

// AsksCPU tells whether the arguments themselves ask for nothing on the cards.
func AsksCPU(args []string) bool {
	flat := []string{}
	for _, a := range args {
		if k, v, ok := strings.Cut(a, "="); ok && strings.HasPrefix(k, "-") {
			flat = append(flat, k, v)
		} else {
			flat = append(flat, a)
		}
	}
	for i := 0; i+1 < len(flat); i++ {
		switch flat[i] {
		case "-ngl", "--gpu-layers", "--n-gpu-layers":
			if flat[i+1] == "0" {
				return true
			}
		case "-dev", "--device", "--gpu":
			if flat[i+1] == "none" {
				return true
			}
		}
	}
	return false
}

// WantedCard returns the number of the imposed card ("-sm none -mg N"), -1 without a choice.
func WantedCard(args []string) int {
	card, alone := -1, false
	for i := 0; i+1 < len(args); i++ {
		switch args[i] {
		case "-sm", "--split-mode":
			alone = args[i+1] == "none"
		case "-mg", "--main-gpu":
			if n, err := strconv.Atoi(args[i+1]); err == nil {
				card = n
			}
		}
	}
	if !alone {
		return -1
	}
	return max(card, 0)
}

// WrongPlace compares what was wanted and what the log says. "": nothing to say, or a mute log.
func WrongPlace(log string, args []string) string {
	cards, _, known := Placed(log)
	if !known {
		return ""
	}
	if len(cards) == 0 {
		return "the engine loaded the whole model on the processor"
	}
	if n := WantedCard(args); n >= 0 {
		for name, mib := range cards {
			if mib > 64 && !strings.HasSuffix(name, strconv.Itoa(n)) {
				return fmt.Sprintf("card %d was asked for, the model is loaded on %s", n, name)
			}
		}
	}
	return ""
}
