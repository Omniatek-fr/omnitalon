// Package sandbox runs code written by the models under test. That code is treated as hostile: it runs in WebAssembly,
// inside a child process that the parent kills when the time is up.
package sandbox

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type State string

const (
	Passed   State = "passed"
	Failed   State = "failed"
	TimedOut State = "timeout"
	Unscored State = "unscored" // the sandbox could not judge: never counted as a wrong answer
)

type Result struct {
	State   State
	Log     string
	Seconds float64

	died    bool // the child ended during the request
	starved bool // the PC had no memory left for the request
}

type Config struct {
	CacheDir  string // compiled WebAssembly; empty or not usable: nothing is kept on disk
	Exe       string // empty: os.Executable()
	MemoryMiB int    // guest memory, 256 by default; the whole child may use 1 GiB
}

const (
	childEnv     = "OMNITALON_CHILD"
	childCommand = "sandbox-child"

	defaultMemoryMiB = 256
	startTimeout     = 120 * time.Second // the first start on a PC compiles CPython

	killTimeout = 10 * time.Second

	// maxReply bounds one line sent by the child: a full log whose every byte is escaped as \u0000, and some room.
	maxReply  = 8 << 20
	maxStderr = 8 << 10
)

// Box keeps one child process open and sends it one request at a time. It is safe for concurrent use.
type Box struct {
	cfg Config

	mu     sync.Mutex
	child  *process
	closed bool
	note   string // what the preparation has to say: it goes at the head of the log of the next answer

	pid atomic.Int64 // process number of the child, 0 when there is none
}

// ChildPID is the process number of the child, or 0. It does not wait for a request in progress.
func (b *Box) ChildPID() int { return int(b.pid.Load()) }

// Open does not start anything: the child starts with the first request.
func Open(cfg Config) *Box {
	if cfg.MemoryMiB == 0 {
		cfg.MemoryMiB = defaultMemoryMiB
	}
	return &Box{cfg: cfg}
}

// Python runs code then tests in the same module. The time the child takes to start is not counted in timeout.
func (b *Box) Python(ctx context.Context, code, tests string, timeout time.Duration) Result {
	var marker [16]byte
	rand.Read(marker[:])
	res, _ := b.ask(ctx, request{Kind: "python", Code: code, Tests: tests, Marker: hex.EncodeToString(marker[:])}, timeout)
	return res
}

// ErrProgram is the error of a program that Box.Kernel started and that did not end well: exit code, crash, time or size of
// its output. ErrMemory means that the PC had no memory left for it. Any other error means that it could not start.
var ErrProgram = errors.New("le programme a échoué")

// ErrStopped is the ErrProgram of a child that died or was killed because time was up. The cause may be outside: an
// antivirus, a PC without memory or that went to sleep.
var ErrStopped = fmt.Errorf("%w avec son processus", ErrProgram)

// Kernel runs /kernel/<main> with stdin and returns its standard output. It is for our own Python code only, which has more
// memory than the answers and never shares an interpreter with them. files are mounted read-only at /kernel.
func (b *Box) Kernel(ctx context.Context, files map[string][]byte, main string, stdin []byte, timeout time.Duration) ([]byte, error) {
	res, rep := b.ask(ctx, request{Kind: "kernel", Files: files, Main: main, Stdin: stdin}, timeout)
	switch {
	case res.State == Passed:
		return rep.Output, nil
	case res.starved:
		return nil, fmt.Errorf("%w\n%s", ErrMemory, res.Log)
	case res.State == TimedOut || res.died:
		return nil, fmt.Errorf("%w : %s", ErrStopped, res.Log)
	case res.State == Failed:
		return nil, fmt.Errorf("%w : %s", ErrProgram, res.Log)
	}
	return nil, errors.New(res.Log)
}

// Close kills the child, after the request in progress if there is one. An error means that the child is still running.
func (b *Box) Close() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.closed = true
	_, err := b.stop()
	return err
}

func (b *Box) ask(ctx context.Context, req request, timeout time.Duration) (Result, reply) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.askLocked(ctx, req, timeout, 0)
}

// askLocked waits timeout + grace for the answer: the child is allowed to stop a request by itself at timeout.
func (b *Box) askLocked(ctx context.Context, req request, timeout, grace time.Duration) (Result, reply) {
	if b.closed {
		return Result{State: Unscored, Log: "bac à sable fermé"}, reply{}
	}
	if err := ctx.Err(); err != nil {
		return Result{State: Unscored, Log: err.Error()}, reply{}
	}
	// Only Python waits for CPython: a query needs the child alone.
	var err error
	if req.Kind == "python" || req.Kind == "kernel" {
		err = b.prepare(ctx)
	} else if b.child == nil {
		err = b.startOnce(ctx)
	}
	if err != nil {
		return Result{State: Unscored, Log: fmt.Sprintf("le bac à sable n'a pas démarré : %v", err)}, reply{}
	}

	begin := time.Now()
	rep, err := b.child.exchange(ctx, req, timeout+grace)
	seconds := time.Since(begin).Seconds()
	if err != nil {
		how, _ := b.stop()
		if errors.Is(err, errTimeout) {
			return Result{State: TimedOut, Log: fmt.Sprintf("délai de %v dépassé%s", timeout, how), Seconds: seconds}, reply{}
		}
		return Result{State: Unscored, Log: fmt.Sprintf("%v%s", err, how), Seconds: seconds, died: errors.Is(err, errDead)}, reply{}
	}
	if req.Kind == "python" && b.note != "" {
		rep.Log, b.note = b.note+"\n"+rep.Log, ""
	}
	if rep.Starved {
		b.stop() // the memory of this child may be the cause: the next request starts in a new one
	}
	return Result{State: rep.State, Log: rep.Log, Seconds: seconds, starved: rep.Starved}, rep
}

// prepare leaves b.child set only when the child has CPython ready to judge.
//
// A damaged cache can make the child fail or crash, and nothing else would ever replace it: a failed preparation
// clears the cache, and is tried again once. After a timeout the user has waited enough: the next request tries again.
func (b *Box) prepare(ctx context.Context) error {
	err := b.prepareOnce(ctx)
	if !errors.Is(err, errNotReady) || errors.Is(err, ErrMemory) || ctx.Err() != nil || b.cfg.CacheDir == "" {
		return err
	}
	if clearCache(b.cfg.CacheDir) != nil || errors.Is(err, errTimeout) {
		return err
	}
	return b.prepareOnce(ctx)
}

func (b *Box) prepareOnce(ctx context.Context) error {
	if b.child == nil {
		if err := b.startOnce(ctx); err != nil {
			return err
		}
	}
	if b.child.prepared {
		return nil
	}
	rep, err := b.child.exchange(ctx, request{Kind: "prepare"}, startTimeout)
	if err == nil && rep.Starved {
		err = ErrMemory
	} else if err == nil && rep.State != Passed {
		err = errors.New(rep.Log)
	}
	if err != nil {
		how, _ := b.stop()
		return fmt.Errorf("%w : %w%s", errNotReady, err, how)
	}
	if rep.Log != "" { // the folder cannot be used: the next children do not try it again
		b.note, b.cfg.CacheDir = rep.Log, ""
	}
	b.child.prepared = true
	return nil
}

// startOnce leaves b.child set only when the child is tied to its limits and ready to answer.
func (b *Box) startOnce(ctx context.Context) error {
	if os.Getenv(childEnv) != "" {
		return errors.New("un enfant ne peut pas en lancer un autre") // a caller that forgot ChildMain would fork forever
	}
	exe := b.cfg.Exe
	if exe == "" {
		var err error
		if exe, err = os.Executable(); err != nil {
			return err
		}
	}
	child, err := startProcess(exe)
	if err != nil {
		return err
	}
	b.child = child
	b.pid.Store(int64(child.cmd.Process.Pid))
	rep, err := child.exchange(ctx, setup{CacheDir: b.cfg.CacheDir, MemoryMiB: b.cfg.MemoryMiB}, startTimeout)
	if err == nil && rep.State != Passed {
		err = errors.New(rep.Log)
	}
	if err != nil {
		how, _ := b.stop()
		return fmt.Errorf("%w : %w%s", errNotReady, err, how)
	}
	return nil
}

// stop kills the child, waits for its end and says how it ended. The error means that it is still running.
func (b *Box) stop() (how string, err error) {
	if b.child == nil {
		return "", nil
	}
	child := b.child
	b.child = nil
	b.pid.Store(0)
	killErr := child.kill()
	select {
	case <-child.done:
	case <-time.After(killTimeout):
		err = fmt.Errorf("le processus d'exécution est encore actif après %v", killTimeout)
		if killErr != nil {
			err = fmt.Errorf("%w : %w", err, killErr)
		}
		return fmt.Sprintf(" (%v)", err), err
	}
	return strings.TrimRight(fmt.Sprintf(" (%v) %s", child.cmd.ProcessState, child.stderr.String()), " \n"), nil
}

var (
	errNotReady = errors.New("préparation interrompue")
	errTimeout  = errors.New("délai dépassé")
	errDead     = errors.New("le processus d'exécution s'est arrêté")
)

// process is the child seen from its parent.
type process struct {
	cmd      *exec.Cmd
	stdin    io.Writer
	stderr   output        // to be read after done
	replies  chan reply    // closed when the child will not answer any more
	done     chan struct{} // closed when the child has ended
	prepared bool          // CPython is ready; owned by Box.mu
	kill     func() error
}

func startProcess(exe string) (*process, error) {
	p := &process{
		cmd:     exec.Command(exe, childCommand),
		stderr:  output{headMax: maxStderr / 2, tailMax: maxStderr / 2},
		replies: make(chan reply, 1),
		done:    make(chan struct{}),
	}
	p.cmd.Env = []string{childEnv + "=1"} // nothing of the user's environment goes further than this process
	p.cmd.Stderr = &p.stderr
	p.cmd.WaitDelay = 5 * time.Second
	stdin, err := p.cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	p.stdin = stdin
	stdout, err := p.cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}

	started := make(chan error)
	go func() {
		// Linux kills the child when the thread that started it ends: this goroutine keeps that thread until then.
		runtime.LockOSThread()
		untie, err := tieBefore(p.cmd)
		if err != nil {
			started <- err
			return
		}
		defer untie() // after Wait
		if err := p.cmd.Start(); err != nil {
			started <- err
			return
		}
		kill, err := tieAfter(p.cmd)
		if err != nil {
			p.cmd.Process.Kill()
			p.cmd.Wait()
			started <- err
			return
		}
		p.kill = sync.OnceValue(func() error {
			// Killing the process alone would be enough: the second way counts if the first one fails.
			return errors.Join(kill(), p.cmd.Process.Kill())
		})
		started <- nil
		p.readReplies(stdout)
		p.kill() // always before Wait: its process number cannot belong to another program yet
		p.cmd.Wait()
		close(p.done)
	}()
	if err := <-started; err != nil {
		return nil, err
	}
	return p, nil
}

// readReplies returns when the child closes its output or breaks the protocol.
func (p *process) readReplies(stdout io.Reader) {
	defer close(p.replies)
	lines := bufio.NewReaderSize(stdout, maxReply)
	for {
		line, err := lines.ReadSlice('\n')
		if err != nil {
			return
		}
		var rep reply
		if err := json.Unmarshal(line, &rep); err != nil {
			return
		}
		switch rep.State {
		case Passed, Failed, Unscored, TimedOut:
		default:
			return
		}
		select {
		case p.replies <- rep:
		default: // an answer to no request
			return
		}
	}
}

// exchange sends one line and waits for one line. After an error the child must be stopped.
func (p *process) exchange(ctx context.Context, message any, timeout time.Duration) (reply, error) {
	line, err := json.Marshal(message)
	if err != nil {
		return reply{}, err
	}
	// A failed write needs no report: the child is dead and replies is closed.
	go p.stdin.Write(append(line, '\n'))

	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case rep, ok := <-p.replies:
		if !ok {
			return reply{}, errDead
		}
		return rep, nil
	case <-timer.C:
		return reply{}, errTimeout
	case <-ctx.Done():
		return reply{}, ctx.Err()
	}
}
