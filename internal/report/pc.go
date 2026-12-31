package report

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/Omniatek-fr/omnitalon/internal/engine/llamacpp"
	"github.com/Omniatek-fr/omnitalon/internal/hardware"
)

// Diag is the text of "omnitalon diag": what the program can read of the PC. The caller masks it.
func Diag(ctx context.Context, dir, version string) string {
	n := &notes{}
	n.line("omnitalon diag\nversion %s, %s/%s", version, runtime.GOOS, runtime.GOARCH)
	n.readings(ctx, dir)
	n.engines(ctx, dir, 2*time.Minute)
	return clean(n.text())
}

func (s Source) pc(ctx context.Context, n *notes) {
	if s.Invented != nil {
		n.line("invented: this is the demo")
		n.understood(*s.Invented)
		return
	}
	folder := s.Models
	if folder == "" {
		folder = s.Dir
	}
	n.readings(ctx, folder)
	if s.Testing {
		n.section("llama.cpp --list-devices", "not asked during a trial: see the log of the engine", nil)
		return
	}
	n.engines(ctx, s.Dir, 20*time.Second)
}

func (n *notes) section(source, text string, err error) {
	var b strings.Builder
	fmt.Fprintf(&b, "\n== %s", source)
	if err != nil {
		fmt.Fprintf(&b, "\nerror: %s", errorText(err))
	}
	if text = strings.TrimSpace(text); text != "" {
		b.WriteString("\n" + text)
	}
	n.add(b.String())
}

func (n *notes) readings(ctx context.Context, folder string) {
	begin := time.Now()
	m := hardware.Diagnose(ctx, folder, n.section)
	n.section("time taken", fmt.Sprintf("%.1f s", time.Since(begin).Seconds()), nil)
	n.understood(m)
}

// understood writes m and what Busy says of it, without the names of the programs of the user.
func (n *notes) understood(m hardware.Machine) {
	busy := hardware.Busy(m)
	m.Programs = slices.Clone(m.Programs)
	for i := range m.Programs {
		m.Programs[i].Name = hardware.PublicName(m.Programs[i].Name)
	}
	for _, f := range busy {
		if names, ok := f.Params["programs"].([]string); ok {
			for i := range names {
				names[i] = hardware.PublicName(names[i])
			}
		}
	}
	n.section("what the program understood", asJSON(m), nil)
	n.section("warnings", asJSON(busy), nil)
}

func (n *notes) engines(ctx context.Context, dir string, limit time.Duration) {
	found := findEngines(dir)
	if len(found) == 0 {
		n.section("llama.cpp --list-devices", "no engine installed", nil)
	}
	for _, bin := range found {
		text, err := listDevices(ctx, bin, limit)
		n.section("llama.cpp --list-devices: "+bin, text, err)
	}
}

func asJSON(v any) string {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err.Error()
	}
	return string(b)
}

// errorText adds the number of a system error: Windows writes its sentences in the language of the user.
func errorText(err error) string {
	if e, ok := errors.AsType[syscall.Errno](err); ok {
		return fmt.Sprintf("%v (code %d)", err, uint32(e))
	}
	if e, ok := errors.AsType[*exec.ExitError](err); ok {
		return fmt.Sprintf("%v (code 0x%X)", err, uint32(e.ExitCode()))
	}
	return err.Error()
}

// findEngines looks for the llama.cpp builds installed under dir, one per variant.
func findEngines(dir string) []string {
	name := "llama-server"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	var out []string
	filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() && d.Name() == name {
			out = append(out, path)
		}
		return nil // a folder that cannot be read hides only its own content
	})
	return out
}

func listDevices(ctx context.Context, bin string, limit time.Duration) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, limit) // an antivirus reads a new engine before its first start
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "--list-devices")
	cmd.Env = llamacpp.ServerEnv(bin)
	cmd.WaitDelay = 5 * time.Second
	hardware.NoWindow(cmd)
	out, err := cmd.CombinedOutput()
	return string(out), err
}
