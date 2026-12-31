// Package launch starts the chosen model for real use and hands it to the user: the command to copy, a shortcut,
// exports to other programs, and the clean-up of what the program downloaded.
package launch

import (
	"errors"
	"strconv"
	"strings"

	"github.com/Omniatek-fr/omnitalon/internal/engine/llamacpp"
	"github.com/Omniatek-fr/omnitalon/internal/fault"
	"github.com/Omniatek-fr/omnitalon/internal/measure"
)

// Ports reserved for the launched model (docs/architecture.md).
const (
	FirstPort = 21110
	LastPort  = 21119
)

// Target is what the answer gives: the model, the files, the engine, and the line the measure really ran.
type Target struct {
	Model    string         // ID of the model
	Name     string         // shown to the user
	Config   measure.Config // the settings of the answer; Files are the paths on this PC
	Server   string         // llama-server of the variant; empty: the first word of Measured
	Measured []string       // measure.Loaded.Command of the answer: program, then options
	Thinking string         // models.Offer.Thinking: "switchable" | "always" | "none"
	Where    string         // api.Option.Where: "card" | "spill" | "ram"; empty: not known
}

// Spec is one server to start: everything the command line and the environment hold.
type Spec struct {
	Bin   string
	Args  []string
	Env   []string // NAME=value, added to the environment of the program
	Port  int
	Alias string
}

// diagnostics only change what the engine writes, never what it computes: they are left out of a launch for use.
var diagnostics = map[string]int{"-lv": 1, "--log-verbosity": 1, "--verbosity": 1, "--metrics": 0}

// NewSpec rewrites the measured line for use: the port, the name of the model, no diagnostic options, and the
// guard of the local server. Every other option stays exactly as it was measured. goos is the system of the
// command ("windows" or "linux"): it decides the environment the engine needs.
func NewSpec(t Target, port int, goos string) (Spec, error) {
	if len(t.Measured) < 2 {
		return Spec{}, fault.New("internal", errors.New("the measured command is missing"))
	}
	bin := t.Server
	if bin == "" {
		bin = t.Measured[0]
	}
	alias := slug(t.Model) // --alias takes a comma-separated list: one name only
	if t.Model == "" {
		alias = "omnitalon"
	}
	var args []string
	host, cors := false, false
	in := t.Measured[1:]
	for i := 0; i < len(in); i++ {
		a := in[i]
		if n, drop := diagnostics[a]; drop {
			i += n
			continue
		}
		switch a {
		case "--port", "--alias":
			if i+1 < len(in) {
				i++
			}
			continue
		case "-m", "--model": // the answer's files are the one source of the model
			if len(t.Config.Files) > 0 && i+1 < len(in) {
				args = append(args, a, t.Config.Files[0])
				i++
				continue
			}
		case "--host":
			host = true
		case "--cors-origins":
			cors = true
		}
		args = append(args, a)
	}
	if !host {
		args = append(args, "--host", "127.0.0.1")
	}
	if !cors {
		args = append(args, "--cors-origins", "localhost")
	}
	args = append(args, "--port", strconv.Itoa(port), "--alias", alias)
	return Spec{Bin: bin, Args: args, Env: envFor(goos, bin), Port: port, Alias: alias}, nil
}

// envFor is the environment of llama-server. Only the program's own system can look at the disk for libraries.
func envFor(goos, bin string) []string {
	if goos == "linux" && isHost("linux") {
		return llamacpp.Env(bin)
	}
	if goos == "darwin" {
		return nil
	}
	return []string{"CUDA_DEVICE_ORDER=PCI_BUS_ID"}
}

func isHost(goos string) bool { return strings.EqualFold(goos, hostOS) }
