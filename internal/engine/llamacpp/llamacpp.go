// Package llamacpp starts and stops a llama-server and reads what it reports about itself.
package llamacpp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Omniatek-fr/omnitalon/internal/engine/proto"
)

const (
	logTailSize = 40

	stopTimeout = 20 * time.Second

	toolTimeout = 2 * time.Minute // --help, --version, --list-devices: an antivirus examines a new engine before it runs
)

// ReadyTimeout is the time given to the server to load the model.
var ReadyTimeout = 15 * time.Minute

// PortRange is a range of local ports, bounds included.
type PortRange struct{ First, Last int }

// The ports of the program: trials use 21200 to 21999, the launched model 21110 to 21119.
var (
	TrialPorts  = PortRange{21200, 21999}
	LaunchPorts = PortRange{21110, 21119}
)

var (
	portMu   sync.Mutex
	nextPort = map[PortRange]int{} // first port to try, per range; absent: not drawn yet
)

// FreePort returns a free port of the trial range.
func FreePort() (int, error) { return TrialPorts.Free() }

// Free returns a free port of the range. The first one is drawn at random: two programs started together do not aim at
// the same. Another program can still take the port before the server: StartCommand checks who answers.
func (r PortRange) Free() (int, error) {
	portMu.Lock()
	defer portMu.Unlock()
	size := r.Last - r.First + 1
	next, ok := nextPort[r]
	if !ok {
		next = r.First + rand.IntN(size)
	}
	for range size {
		p := next
		if next++; next > r.Last {
			next = r.First
		}
		nextPort[r] = next
		l, err := net.Listen("tcp", "127.0.0.1:"+strconv.Itoa(p))
		if err == nil {
			l.Close()
			return p, nil
		}
	}
	return 0, fmt.Errorf("no free port between %d and %d", r.First, r.Last)
}

func has(help, flag string) bool {
	return regexp.MustCompile(`(^|[\s,])` + regexp.QuoteMeta(flag) + `([\s,=]|$)`).MatchString(help)
}

// SamplingFlags maps the sampling settings to their option.
var SamplingFlags = [][2]string{{"temp", "--temp"}, {"top_p", "--top-p"}, {"top_k", "--top-k"}, {"min_p", "--min-p"},
	{"presence_penalty", "--presence-penalty"}, {"repeat_penalty", "--repeat-penalty"}}

// Number returns the value of a setting as text.
func Number(v any) (string, bool) {
	switch x := v.(type) {
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64), true
	case int:
		return strconv.Itoa(x), true
	case string:
		return x, x != ""
	}
	return "", false
}

// BuildArgs builds the command line; help is the output of `llama-server --help` (an option it does not list is not set).
// The extra arguments come before the options that keep the server on this PC (model, address, port, origins): the last
// occurrence of an option wins in llama.cpp, so nothing in the extra arguments can open the server to the network or to
// a web page.
func BuildArgs(job proto.Job, port int, help string) []string {
	s := job.Settings
	parallel := max(s.Parallel, 1)
	ctx := s.Ctx
	if ctx <= 0 {
		ctx = 16384
	}
	a := []string{"-c", strconv.Itoa(ctx * parallel), "-np", strconv.Itoa(parallel), "--jinja", "--metrics"}
	if has(help, "--flash-attn") {
		a = append(a, "-fa", "on")
	}
	if has(help, "--cache-ram") {
		a = append(a, "--cache-ram", "0")
	}
	if has(help, "--fit") {
		a = append(a, "--fit", "on")
		if s.KeepMiB > 0 && has(help, "--fit-target") {
			a = append(a, "--fit-target", strconv.Itoa(s.KeepMiB))
		}
	}
	if has(help, "--log-verbosity") { // b13368 writes the placement on the cards ("offloaded X/Y layers") at this level only
		a = append(a, "-lv", "4")
	}
	if (s.Think == "on" || s.Think == "off") && has(help, "--reasoning") {
		a = append(a, "--reasoning", s.Think)
	} else if s.Think == "off" && has(help, "--reasoning-budget") {
		a = append(a, "--reasoning-budget", "0")
	}
	for _, f := range SamplingFlags {
		if v, ok := Number(s.Sampling[f[0]]); ok {
			a = append(a, f[1], v)
		}
	}
	a = append(a, s.ExtraArgs...)
	return append(a, "-m", job.Model.Path, "--host", "127.0.0.1", "--port", strconv.Itoa(port), "--cors-origins", "localhost")
}

type Server struct {
	BaseURL     string
	Version     string
	CommandLine []string
	LogPath     string
	cmd         *exec.Cmd
	exited      chan struct{} // closed when the program has ended
	tree        func() error  // kills the program and its descendants (nil: impossible, the program alone)
	release     func()        // releases what tree holds (nil: nothing)

	mu     sync.Mutex
	reaped bool // Linux and macOS: the process number, or the one of the group, may already belong to another program
}

// Fault codes of a start that failed.
const (
	CodeStart     = "engine.start"
	CodeGlibc     = "engine.glibc"     // the system library is too old for this build
	CodeVCRuntime = "engine.vcruntime" // Windows lacks the Visual C++ runtime
	CodeMacOS     = "engine.macos"     // macOS is too old for this build
)

// StartError means that the server did not start. Reason says why, in English, for the log; Code is the fault code the
// interface translates; LogTail holds the last lines of its log.
type StartError struct {
	Code    string
	Reason  string
	LogTail []string
}

func (e *StartError) Error() string {
	if len(e.LogTail) == 0 {
		return e.Reason
	}
	return e.Reason + "\n" + strings.Join(e.LogTail, "\n")
}

func startError(reason string, exit *exitError, tail []string) *StartError {
	return &StartError{Code: classify(exit, tail), Reason: reason, LogTail: tail}
}

// classify turns how a program ended, and what it wrote, into a fault code.
func classify(exit *exitError, lines []string) string {
	if exit != nil && uint32(exit.Code) == missingDLL {
		return CodeVCRuntime
	}
	for _, l := range lines {
		if strings.Contains(l, "GLIBC_") && strings.Contains(l, "not found") {
			return CodeGlibc
		}
		if strings.Contains(l, "which is newer than running OS") { // the loader of macOS
			return CodeMacOS
		}
	}
	return CodeStart
}

func tail(path string, n int) []string {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	var lines []string
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<16), 1<<24)
	for sc.Scan() {
		lines = append(lines, sc.Text())
		if len(lines) > n {
			lines = lines[1:]
		}
	}
	return lines
}

// missingDLL is the code Windows gives when a library that the program asks for is not found.
const missingDLL = 0xC0000135

// VCRedistURL is the page of Microsoft that gives the Visual C++ 2015-2022 (x64) component. Defined here only.
const VCRedistURL = "https://aka.ms/vs/17/release/vc_redist.x64.exe"

// exitError says how a program ended. Code is the exit code, or -1 when a signal ended it.
type exitError struct {
	Code int
	Text string
}

func (e *exitError) Error() string { return e.Text }

func ending(state *os.ProcessState) *exitError {
	switch {
	case state == nil:
		return &exitError{Code: -1, Text: "unreadable end"}
	case state.Exited():
		// Windows gives its start errors in hexadecimal.
		return &exitError{Code: state.ExitCode(), Text: fmt.Sprintf("exit code 0x%X", uint32(state.ExitCode()))}
	}
	return &exitError{Code: -1, Text: state.String()} // killed by a signal
}

// launch starts a program tied to ours: it dies with it. end is called when the program is over.
func launch(cmd *exec.Cmd, end func()) (*Server, error) {
	s := &Server{cmd: cmd, exited: make(chan struct{})}
	started := make(chan error, 1)
	go func() {
		// The thread that starts the program stays alive as long as the program runs (life tie on Linux).
		runtime.LockOSThread()
		defer close(s.exited)
		defer end()
		untie, err := tieBefore(cmd)
		if err != nil {
			started <- fmt.Errorf("cannot tie the engine to the program: %w", err)
			return
		}
		defer untie()
		if err := cmd.Start(); err != nil {
			started <- fmt.Errorf("cannot start: %w", err)
			return
		}
		// The tie is made before reap, which releases the process number: another program could carry it afterwards.
		err = tieAfter(cmd)
		if err != nil {
			cmd.Process.Kill()
			err = fmt.Errorf("cannot tie the engine to the program: %w", err)
		} else {
			// After tieAfter: Windows nests a Job only inside a Job already assigned. The reverse order would refuse a second server.
			s.tree, s.release = treeOf(s)
		}
		started <- err
		reap(s)
	}()
	if err := <-started; err != nil {
		select {
		case <-s.exited:
		case <-time.After(stopTimeout):
		}
		return nil, err
	}
	return s, nil
}

// run runs a short command of the engine, tied to the program like the server, and returns everything it writes. When
// the program ends with a failure the error is an *exitError.
func run(ctx context.Context, bin string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, toolTimeout)
	defer cancel()
	var out bytes.Buffer
	cmd := exec.Command(bin, args...)
	cmd.Env = ServerEnv(bin)
	cmd.Stdout, cmd.Stderr = &out, &out
	cmd.WaitDelay = 5 * time.Second // a descendant can keep the output open
	s, err := launch(cmd, func() {})
	if err != nil {
		return "", err
	}
	defer s.Stop()
	select {
	case <-s.exited:
	case <-ctx.Done():
		return "", fmt.Errorf("command interrupted: %w", ctx.Err())
	}
	if state := cmd.ProcessState; state == nil || !state.Success() {
		return out.String(), ending(state)
	}
	return out.String(), nil
}

// Start starts the server on a port of the trial range and waits until it answers on /health.
func Start(ctx context.Context, job proto.Job, logPath string) (*Server, error) {
	return StartIn(ctx, job, logPath, TrialPorts)
}

// StartIn starts the server on a port of the given range. The options of Settings.ExtraArgs come before those that keep
// the server on this PC.
func StartIn(ctx context.Context, job proto.Job, logPath string, ports PortRange) (*Server, error) {
	bin := job.Engine.ServerPath
	if _, err := os.Stat(bin); err != nil {
		return nil, &StartError{Code: CodeStart, Reason: "engine not found: " + bin}
	}
	if _, err := os.Stat(job.Model.Path); err != nil {
		return nil, &StartError{Code: CodeStart, Reason: "model not found: " + job.Model.Path}
	}
	// Without the help, BuildArgs would leave settings aside and the measures would be made with others.
	help, err := run(ctx, bin, "--help")
	if err == nil && strings.TrimSpace(help) == "" {
		err = errors.New("empty answer")
	}
	if err != nil {
		var exit *exitError
		errors.As(err, &exit)
		tail := lastLines(help)
		return nil, startError("the engine does not give its options (--help): "+err.Error(), exit, tail)
	}
	if !has(help, "--cors-origins") {
		return nil, &StartError{Code: CodeStart, Reason: "this engine does not know --cors-origins: any web page could talk to the model"}
	}
	port, err := ports.Free() // after --help: the port stays free for less time
	if err != nil {
		return nil, &StartError{Code: CodeStart, Reason: err.Error()}
	}
	alias := fmt.Sprintf("omnitalon-%016x", rand.Uint64())
	args := append(BuildArgs(job, port, help), "--alias", alias)
	s, err := StartCommand(ctx, Command{Bin: bin, Args: args, Env: Env(bin), LogPath: logPath, ReadyPath: "/health", Port: port, Alias: alias})
	if err != nil {
		return nil, err
	}
	version, _ := run(ctx, bin, "--version") // information only: the server already works
	for _, l := range strings.Split(version, "\n") {
		if strings.Contains(l, "version") {
			s.Version = strings.TrimSpace(l)
			break
		}
	}
	return s, nil
}

func lastLines(text string) []string {
	if text = strings.TrimSpace(text); text == "" {
		return nil
	}
	lines := strings.Split(text, "\n")
	return lines[max(0, len(lines)-logTailSize):]
}

// Command is a server to start.
type Command struct {
	Bin       string
	Args      []string
	Env       []string // added to the environment of the program
	LogPath   string
	ReadyPath string // GET that must answer 200
	Port      int
	Alias     string // name that /v1/models must give: it proves that this server is ours (empty: not checked)
}

// StartCommand starts the program, ties it to ours and waits until ReadyPath answers.
func StartCommand(ctx context.Context, c Command) (*Server, error) {
	logf, err := os.Create(c.LogPath)
	if err != nil {
		return nil, &StartError{Code: CodeStart, Reason: err.Error()}
	}
	cmd := exec.Command(c.Bin, c.Args...)
	cmd.Env = serverEnv(c.Env)
	cmd.Stdout, cmd.Stderr = logf, logf
	s, err := launch(cmd, func() { logf.Close() })
	if err != nil {
		return nil, &StartError{Code: CodeStart, Reason: err.Error()}
	}
	s.BaseURL, s.CommandLine, s.LogPath = "http://127.0.0.1:"+strconv.Itoa(c.Port), append([]string{c.Bin}, c.Args...), c.LogPath
	fail := func(reason string, exit *exitError) (*Server, error) {
		s.Stop()
		lines := tail(c.LogPath, logTailSize)
		if len(lines) == 0 {
			reason += "; empty log: " + c.LogPath
		} else {
			reason += "; end of the log:"
		}
		return nil, startError(reason, exit, lines)
	}
	deadline := time.Now().Add(ReadyTimeout)
	client := &http.Client{Timeout: 3 * time.Second}
	for {
		// 200 is not enough: another program can hold the port while our server stops.
		if code, _ := get(client, s.BaseURL+c.ReadyPath); code == 200 && s.running() {
			if c.Alias == "" {
				return s, nil
			}
			code, body := get(client, s.BaseURL+"/v1/models")
			switch {
			case !s.running(), code == 0, code == 503: // ended, mute or still loading
			case code == 200 && names(body, c.Alias):
				return s, nil
			default:
				return fail(fmt.Sprintf("another program answers on port %d: start the trial again", c.Port), nil)
			}
		}
		select {
		case <-s.exited:
			exit := ending(cmd.ProcessState)
			return fail("the server stopped while starting, "+exit.Text, exit)
		case <-ctx.Done():
			return fail("start cancelled", nil)
		case <-time.After(500 * time.Millisecond):
		}
		if time.Now().After(deadline) {
			return fail("the server is not ready after "+ReadyTimeout.String(), nil)
		}
	}
}

// get returns the code and the beginning of the answer; 0 without answer.
func get(client *http.Client, url string) (int, []byte) {
	resp, err := client.Get(url)
	if err != nil {
		return 0, nil
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return 0, nil
	}
	return resp.StatusCode, body
}

// names tells whether the answer of /v1/models gives this name. llama.cpp b13368 puts the first alias in "id" and all of
// them in "aliases".
func names(body []byte, alias string) bool {
	var models struct {
		Data []struct {
			ID      string   `json:"id"`
			Aliases []string `json:"aliases"`
		} `json:"data"`
	}
	if json.Unmarshal(body, &models) != nil {
		return false
	}
	for _, m := range models.Data {
		if m.ID == alias || slices.Contains(m.Aliases, alias) {
			return true
		}
	}
	return false
}

func (s *Server) running() bool {
	select {
	case <-s.exited:
		return false
	default:
		return true
	}
}

// Stop stops the process started by Start, and only it, with its descendants.
func (s *Server) Stop() error {
	if s.cmd == nil {
		return nil
	}
	if s.release != nil {
		defer s.release()
	}
	if !s.running() {
		if s.tree != nil {
			s.tree() // a launcher can end before what it started
		}
		return nil
	}
	if err := s.killTree(); err != nil {
		return err
	}
	select {
	case <-s.exited:
		return nil
	case <-time.After(stopTimeout):
		return errors.New("the server does not stop")
	}
}

// killTree kills the program and its descendants: a launcher that starts another one must not leave the rest loading the model.
func (s *Server) killTree() error {
	if s.tree != nil && s.tree() == nil {
		return nil
	}
	return s.cmd.Process.Kill()
}

// PID returns the number of the server process (0 when unknown).
func (s *Server) PID() int {
	if s == nil || s.cmd == nil || s.cmd.Process == nil {
		return 0
	}
	return s.cmd.Process.Pid
}

// LogTail returns the last lines of the log of the server.
func (s *Server) LogTail() []string {
	if s.LogPath == "" {
		return nil
	}
	return tail(s.LogPath, logTailSize)
}
