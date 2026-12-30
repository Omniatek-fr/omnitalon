package sandbox

import (
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"runtime"
	"strings"
	"testing/fstest"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/experimental"
	"github.com/tetratelabs/wazero/imports/wasi_snapshot_preview1"
	"github.com/tetratelabs/wazero/sys"
)

// Both files are produced by `go run ./tools/assets`.
var (
	//go:embed assets/python.wasm.gz
	pythonWasm []byte
	//go:embed assets/stdlib.zip
	pythonStdlib []byte
)

//go:embed driver.py
var pythonDriver string

// pythonStart runs the driver outside __main__, which is left empty for the answer.
var pythonStart = fmt.Sprintf("exec(%q, {'__builtins__': dict(__builtins__.__dict__)})", pythonDriver)

// kernelMemoryMiB is the guest memory of our own Python code. wazero limits memory per runtime, so it has its own.
const kernelMemoryMiB = 512

// python holds CPython compiled once; each request gets a new instance of it.
type python struct {
	runtime  wazero.Runtime
	compiled wazero.CompiledModule
	stdlib   fs.FS

	minMemory, maxMemory int // of one instance, in bytes
}

// openCache returns what lets several runtimes share the compiled code, on disk too unless dir is empty.
func openCache(dir string) (wazero.CompilationCache, error) {
	if dir == "" {
		return wazero.NewCompilationCache(), nil
	}
	return wazero.NewCompilationCacheWithDir(dir)
}

// openPython returns only an interpreter that has just run a program: from then on, a failure comes from the answer.
func openPython(ctx context.Context, cache wazero.CompilationCache, memoryMiB int) (*python, error) {
	packed, err := gzip.NewReader(bytes.NewReader(pythonWasm))
	if err != nil {
		return nil, err
	}
	wasm, err := io.ReadAll(packed)
	if err != nil {
		return nil, err
	}
	stdlib, err := zip.NewReader(bytes.NewReader(pythonStdlib), int64(len(pythonStdlib)))
	if err != nil {
		return nil, err
	}

	p := &python{stdlib: stdlib}
	if err := p.compile(ctx, wasm, cache, memoryMiB); err != nil {
		p.runtime.Close(ctx)
		return nil, err
	}
	if probe := p.judge(ctx, "", "", "ready"); probe.Starved {
		return nil, ErrMemory
	} else if probe.State != Passed {
		return nil, fmt.Errorf("Python ne fonctionne pas : %s", probe.Log)
	}
	return p, nil
}

func (p *python) compile(ctx context.Context, wasm []byte, cache wazero.CompilationCache, memoryMiB int) error {
	p.runtime = wazero.NewRuntimeWithConfig(ctx, wazero.NewRuntimeConfigCompiler().
		WithCompilationCache(cache).
		WithMemoryLimitPages(uint32(memoryMiB)*16).
		// Checking the context in each loop makes Python three times slower: the parent kills this process instead.
		WithCloseOnContextDone(false))
	if _, err := wasi_snapshot_preview1.Instantiate(ctx, p.runtime); err != nil {
		return err
	}
	var err error
	if p.compiled, err = p.runtime.CompileModule(ctx, wasm); err != nil {
		return err
	}
	p.maxMemory = memoryMiB << 20
	for _, memory := range p.compiled.ExportedMemories() { // CPython has one
		p.minMemory = int(memory.Min()) << 16
	}
	return nil
}

var errNotStarted = errors.New("Python n'a pas démarré")

// ErrMemory: the system refused memory that the sandbox allows. The program that asked for it is not judged, and the child
// is replaced, because its own memory may have grown with the requests before.
var ErrMemory = errors.New("ce PC n'a plus assez de mémoire libre : fermez d'autres programmes, puis relancez l'essai")

// run gives a program to a new instance. files is the only folder that it sees, with the library. No error means that the
// program ended with the exit code 0. starved means that the system refused memory below the limit of the guest: a failure
// may then come from the PC.
func (p *python) run(ctx context.Context, files wazero.FSConfig, stdin io.Reader, stdout, stderr io.Writer, args ...string) (starved bool, err error) {
	memory, err := newGuestMemory(p.minMemory, p.maxMemory)
	if err != nil {
		return true, fmt.Errorf("%w : %w", errNotStarted, err)
	}
	defer memory.Free() // after the end of the instance
	ctx = experimental.WithMemoryAllocator(ctx, memory)
	instance, err := p.runtime.InstantiateModule(ctx, p.compiled, wazero.NewModuleConfig().
		WithName("").
		WithStartFunctions(). // started below, to tell a sandbox that breaks from a program that fails
		WithArgs(append([]string{"python", "-I", "-S", "-B"}, args...)...).
		WithEnv("PYTHONHASHSEED", "0").
		WithStdin(stdin).
		WithStdout(stdout).
		WithStderr(stderr).
		WithFSConfig(files.WithFSMount(p.stdlib, "/lib/python3.14")).
		WithSysWalltime().
		WithSysNanotime().
		WithRandSource(rand.Reader))
	if err != nil {
		return memory.refused, fmt.Errorf("%w : %w", errNotStarted, err)
	}
	defer instance.Close(ctx)

	_, err = instance.ExportedFunction("_start").Call(ctx)
	if exit, ok := errors.AsType[*sys.ExitError](err); ok && exit.ExitCode() == 0 {
		return memory.refused, nil
	}
	return memory.refused, err
}

// judge passes an answer only if the driver says so after the last test. Any other ending is a failure of the answer,
// unless the driver or the host says that the sandbox is at fault, or the PC had no memory left.
//
// This holds against mistakes and against tests that an answer skips, not against an answer written to cheat: it shares
// its interpreter with the driver, so it can read the marker through sys._getframe and forge a pass, or raise
// RuntimeError("can't start new thread") to be left out of the score. Such an answer spoils its own score and nothing
// else: what protects the PC is the WebAssembly guest and the limits of the child, not the marker.
func (p *python) judge(ctx context.Context, code, tests, marker string) (rep reply) {
	log := &output{headMax: maxLog / 2, tailMax: maxLog/2 - len(cutMark)}
	stdin := strings.NewReader(fmt.Sprintf("%s %d\n%s%s", marker, len(code), code, tests))
	starved, err := p.run(ctx, wazero.NewFSConfig(), stdin, log, log, "-c", pythonStart)
	defer func() { rep.Starved = starved }()
	if errors.Is(err, errNotStarted) {
		return reply{State: Unscored, Log: err.Error()}
	}
	if _, exited := errors.AsType[*sys.ExitError](err); err != nil && !exited {
		fmt.Fprintf(log, "\n%v\n", err) // the interpreter crashed
	}
	text := log.String()
	if _, ok := errors.AsType[runtime.Error](err); ok {
		return reply{State: Unscored, Log: text} // a bug of the host, not of the answer
	}
	if err == nil {
		for _, state := range []State{Passed, Unscored} {
			if before, ok := strings.CutSuffix(text, fmt.Sprintf("\n%s %s\n", marker, state)); ok {
				return reply{State: state, Log: before}
			}
		}
	}
	if starved {
		return reply{State: Unscored, Log: fmt.Sprintf("%s\n%v", text, ErrMemory)}
	}
	return reply{State: Failed, Log: text}
}

// kernel runs our own code. Failed means that the program started and did not end well, Unscored that it did not start or
// that the PC had no memory left: even its result is then refused, as our code may have taken a MemoryError for a mistake
// of an answer.
func (p *python) kernel(ctx context.Context, req request) (rep reply) {
	files := fstest.MapFS{}
	for name, data := range req.Files {
		files[name] = &fstest.MapFile{Data: data, Mode: 0o444}
	}
	stdout := &output{headMax: maxKernelOutput}
	stderr := &output{headMax: maxStderr / 2, tailMax: maxStderr / 2}
	starved, err := p.run(ctx, wazero.NewFSConfig().WithFSMount(files, "/kernel"), bytes.NewReader(req.Stdin), stdout, stderr, "/kernel/"+req.Main)
	defer func() { rep.Starved = starved }()
	switch {
	case errors.Is(err, errNotStarted):
		return reply{State: Unscored, Log: err.Error()}
	case starved:
		return reply{State: Unscored, Log: stderr.String()}
	case err != nil:
		return reply{State: Failed, Log: fmt.Sprintf("%v\n%s", err, stderr)}
	case stdout.cut:
		return reply{State: Failed, Log: fmt.Sprintf("résultat de plus de %d octets", maxKernelOutput)}
	}
	return reply{State: Passed, Output: stdout.head}
}
