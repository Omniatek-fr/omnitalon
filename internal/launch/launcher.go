package launch

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strconv"
	"sync"
	"time"

	"github.com/Omniatek-fr/omnitalon/internal/api"
	"github.com/Omniatek-fr/omnitalon/internal/engine/llamacpp"
	"github.com/Omniatek-fr/omnitalon/internal/fault"
	"github.com/Omniatek-fr/omnitalon/internal/hardware"
)

// Process is a started engine.
type Process interface {
	Stop() error
	PID() int
}

// Engine starts a server and returns once it answers. An error that is not a *fault.Fault is ours.
type Engine interface {
	Start(ctx context.Context, s Spec, logPath string) (Process, error)
}

// LlamaCPP starts llama-server tied to this program, like the measures do.
type LlamaCPP struct{}

func (LlamaCPP) Start(ctx context.Context, s Spec, logPath string) (Process, error) {
	srv, err := llamacpp.StartCommand(ctx, llamacpp.Command{Bin: s.Bin, Args: s.Args, Env: s.Env, LogPath: logPath,
		ReadyPath: "/health", Port: s.Port, Alias: s.Alias})
	if err != nil {
		var se *llamacpp.StartError
		if errors.As(err, &se) {
			return nil, fault.New("engine.start", err, "reason", se.Reason, "log", se.LogTail)
		}
		return nil, fault.New("engine.start", err)
	}
	return srv, nil
}

// missesToStop is how many answers of /health in a row may fail before a model is called dead: a PC that swaps can be late.
const missesToStop = 3

// Launcher keeps one launched model at a time.
type Launcher struct {
	Engine  Engine
	LogPath string
	// Taken says that a port is in use. The default tries to listen on it.
	Taken func(port int) bool
	// Help gives the output of "<bin> --help". Without it the options of the engine are not checked.
	Help func(bin string) (string, error)

	work   sync.Mutex // one Start or Stop at a time; a Start lasts as long as the model takes to load
	mu     sync.Mutex // guards cur and misses; never held while the engine loads
	cur    *running
	misses int
}

type running struct {
	target Target
	spec   Spec
	proc   Process
}

func (l *Launcher) current() *running {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.cur
}

// Command is the line to copy for the model: the same options as a start, on the port a start would take.
func (l *Launcher) Command(shell string, t Target, goos string) (string, error) {
	port, err := l.port()
	if err != nil {
		return "", err
	}
	s, err := NewSpec(t, port, goos)
	if err != nil {
		return "", err
	}
	return Command(shell, s)
}

// Start stops the model that runs, then starts t on the first free port of the range. State and Stop answer while
// the model loads: Stop waits for the start to end, State reports nothing running.
func (l *Launcher) Start(ctx context.Context, t Target) (api.Launched, error) {
	l.work.Lock()
	defer l.work.Unlock()
	spec, err := NewSpec(t, FirstPort, runtime.GOOS)
	if err != nil {
		return api.Launched{}, err
	}
	// Everything that can be refused is checked before the model that runs is stopped.
	for _, f := range append([]string{spec.Bin}, t.Config.Files...) {
		if st, err := os.Stat(f); err != nil || !st.Mode().IsRegular() {
			return api.Launched{}, fault.New("engine.start", err, "reason", "file", "file", f)
		}
	}
	if l.Help != nil {
		help, err := l.Help(spec.Bin)
		if err != nil {
			return api.Launched{}, fault.New("engine.start", err, "reason", "help")
		}
		if !hasOption(help, "--cors-origins") { // without it any web page could talk to the model
			return api.Launched{}, fault.New("engine.start", nil, "reason", "cors")
		}
	}
	if err := l.stop(); err != nil {
		return api.Launched{}, fault.New("engine.start", err, "reason", "previous")
	}
	port, err := l.port()
	if err != nil {
		return api.Launched{}, err
	}
	spec, err = NewSpec(t, port, runtime.GOOS)
	if err != nil {
		return api.Launched{}, err
	}
	proc, err := l.Engine.Start(ctx, spec, l.LogPath)
	if err != nil {
		f := fault.Of(err)
		return api.Launched{Model: t.Model, Fault: f}, f
	}
	r := &running{target: t, spec: spec, proc: proc}
	l.mu.Lock()
	l.cur, l.misses = r, 0
	l.mu.Unlock()
	return launched(r, true), nil
}

// Stop stops the launched model. Nothing running is not an error.
func (l *Launcher) Stop() error {
	l.work.Lock()
	defer l.work.Unlock()
	return l.stop()
}

func (l *Launcher) stop() error {
	r := l.current()
	if r == nil {
		return nil
	}
	if err := r.proc.Stop(); err != nil {
		return err
	}
	l.mu.Lock()
	l.cur = nil
	l.mu.Unlock()
	return nil
}

// Look is State for the diagnostic file: it counts no miss, so that the page still learns that the model died.
func (l *Launcher) Look() api.Launched {
	r := l.current()
	if r == nil {
		return api.Launched{}
	}
	return launched(r, healthy(r.spec.Port))
}

// State asks the engine. A model is reported as stopped, with the fault, after missesToStop failed answers in a row.
func (l *Launcher) State() api.Launched {
	r := l.current()
	if r == nil {
		return api.Launched{}
	}
	if healthy(r.spec.Port) {
		l.mu.Lock()
		l.misses = 0
		l.mu.Unlock()
		return launched(r, true)
	}
	l.mu.Lock()
	l.misses++
	late := l.misses < missesToStop
	l.mu.Unlock()
	if late {
		return launched(r, true)
	}
	dead := launched(r, false)
	var how error
	if srv, ok := r.proc.(*llamacpp.Server); ok {
		if text := srv.Ended(); text != "" {
			how = errors.New(text)
		}
	}
	dead.Fault = fault.New("engine.dies", how, "reason", "launch")
	if l.work.TryLock() { // not while a start or a stop is going on
		if l.current() == r && r.proc.Stop() == nil {
			l.mu.Lock()
			l.cur = nil
			l.mu.Unlock()
		}
		l.work.Unlock()
	}
	return dead
}

func launched(r *running, up bool) api.Launched {
	base := "http://127.0.0.1:" + strconv.Itoa(r.spec.Port)
	return api.Launched{Running: up, Model: r.target.Model, ChatURL: base + "/", APIURL: base + "/v1"}
}

func healthy(port int) bool {
	client := http.Client{Timeout: time.Second}
	resp, err := client.Get("http://127.0.0.1:" + strconv.Itoa(port) + "/health")
	if err != nil {
		return false
	}
	resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}

// port is the first free port of the range, always in the same order: a model keeps its port from one start to the next.
func (l *Launcher) port() (int, error) {
	taken := l.Taken
	if taken == nil {
		taken = func(p int) bool {
			ln, err := net.Listen("tcp", "127.0.0.1:"+strconv.Itoa(p))
			if err != nil {
				return true
			}
			ln.Close()
			return false
		}
	}
	for p := FirstPort; p <= LastPort; p++ {
		if !taken(p) {
			return p, nil
		}
	}
	return 0, fault.New("engine.start", fmt.Errorf("no free port"), "reason", "port", "first", FirstPort, "last", LastPort)
}

func hasOption(help, flag string) bool {
	return regexp.MustCompile(`(^|[\s,])` + regexp.QuoteMeta(flag) + `([\s,=]|$)`).MatchString(help)
}

// EngineHelp runs "<bin> --help" with the environment the engine needs.
func EngineHelp(bin string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "--help")
	cmd.Env = llamacpp.ServerEnv(bin)
	hardware.NoWindow(cmd)
	out, err := cmd.CombinedOutput()
	if len(out) > 0 {
		return string(out), nil // some builds exit non-zero after printing the help
	}
	return "", err
}
