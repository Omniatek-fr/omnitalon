package sandbox

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"runtime/debug"
	"strings"

	"github.com/tetratelabs/wazero"
)

// The parent and the child exchange one JSON value per line: a setup first, then requests. Each gets one reply.
type (
	setup struct {
		CacheDir  string `json:"cache_dir"`
		MemoryMiB int    `json:"memory_mib"`
	}
	request struct {
		Kind   string `json:"kind"`
		Code   string `json:"code"`
		Tests  string `json:"tests"`
		Marker string `json:"marker"`

		// Kind "sql": Code is the query of the model.
		Setup     string `json:"setup"`
		TimeoutMS int64  `json:"timeout_ms"`

		// Kind "kernel".
		Files map[string][]byte `json:"files,omitempty"`
		Main  string            `json:"main,omitempty"`
		Stdin []byte            `json:"stdin,omitempty"`
	}
	reply struct {
		State State  `json:"state"`
		Log   string `json:"log"`
		// Kind "sql": one JSON value per cell.
		Rows [][]json.RawMessage `json:"rows,omitempty"`
		// Kind "kernel".
		Output []byte `json:"output,omitempty"`
		// The system refused memory that the guest was allowed to have.
		Starved bool `json:"starved,omitempty"`
	}
)

const (
	maxLog      = 1 << 20
	childMemory = 1 << 30 // whole child: guest, compiler and host

	maxKernelOutput = 5 << 20 // in base64, less than maxReply
)

// ChildMain is the body of `omnitalon sandbox-child`. It returns the exit code of the process.
//
// It does nothing before the setup arrives: the parent sends it once the child is tied to its life and its limits.
func ChildMain(in io.Reader, out io.Writer) int {
	ctx := context.Background()
	requests, replies := json.NewDecoder(in), json.NewEncoder(out)

	var conf setup
	if err := requests.Decode(&conf); err != nil {
		return 1
	}
	if err := limitChild(); err != nil {
		replies.Encode(reply{State: Unscored, Log: err.Error()})
		return 1
	}
	// Ready: CPython is prepared on request, so that a query does not wait for it.
	if err := replies.Encode(reply{State: Passed}); err != nil {
		return 1
	}
	var cache wazero.CompilationCache
	var python, kernel *python // kernel is for our own code: no answer ever runs in it
	var db sqlSession

	for {
		debug.FreeOSMemory() // what the last request left in the heap, before the next guest grows
		var req request
		if err := requests.Decode(&req); err == io.EOF {
			return 0
		} else if err != nil {
			return 1
		}
		var rep reply
		switch req.Kind {
		case "prepare":
			rep = reply{State: Passed}
			if python == nil {
				var err error
				if python, cache, rep.Log, err = preparePython(ctx, conf); err != nil {
					rep = reply{State: Unscored, Log: err.Error(), Starved: errors.Is(err, ErrMemory)}
				}
			}
		case "python":
			if python == nil {
				rep = reply{State: Unscored, Log: "Python n'est pas préparé"}
			} else {
				rep = python.judge(ctx, req.Code, req.Tests, req.Marker)
			}
		case "kernel":
			var err error
			if python == nil {
				err = errors.New("Python n'est pas préparé")
			} else if kernel == nil {
				kernel, err = openPython(ctx, cache, kernelMemoryMiB)
			}
			if err != nil {
				rep = reply{State: Unscored, Log: err.Error(), Starved: errors.Is(err, ErrMemory)}
			} else {
				rep = kernel.kernel(ctx, req)
			}
		case "sql-setup":
			rep = db.setup(ctx, req)
		case "sql":
			rep = db.query(ctx, req)
		default:
			rep = reply{State: Unscored, Log: fmt.Sprintf("demande inconnue : %q", req.Kind)}
		}
		if err := replies.Encode(rep); err != nil {
			return 1
		}
	}
}

// preparePython opens the interpreter of the answers, and the cache that lets the kernel use the same compiled code. A
// folder that cannot be used (full disk, no right to write) only costs time: CPython is then compiled in memory, and note
// says why.
func preparePython(ctx context.Context, conf setup) (p *python, cache wazero.CompilationCache, note string, err error) {
	if conf.CacheDir != "" {
		p, cache, err = openWithCache(ctx, conf)
		if !diskError(err) {
			return p, cache, "", err
		}
		note = fmt.Sprintf("le cache compilé ne s'écrit pas sur le disque, Python est préparé en mémoire (plus lent à chaque démarrage) : %v", err)
		debug.FreeOSMemory()
	}
	conf.CacheDir = ""
	p, cache, err = openWithCache(ctx, conf)
	return p, cache, note, err
}

// errCacheFolder: the folder of the cache cannot be read or made. wazero gives these errors as text only.
var errCacheFolder = errors.New("dossier du cache inutilisable")

func diskError(err error) bool {
	if errors.Is(err, errCacheFolder) {
		return true
	}
	_, path := errors.AsType[*fs.PathError](err)
	_, link := errors.AsType[*os.LinkError](err)
	_, call := errors.AsType[*os.SyscallError](err)
	return path || link || call
}

func openWithCache(ctx context.Context, conf setup) (*python, wazero.CompilationCache, error) {
	if conf.CacheDir != "" {
		if err := verifyCache(conf.CacheDir); err != nil {
			return nil, nil, fmt.Errorf("%w : %w", errCacheFolder, err)
		}
	}
	cache, err := openCache(conf.CacheDir)
	if err != nil {
		return nil, nil, fmt.Errorf("%w : %w", errCacheFolder, err)
	}
	p, err := openPython(ctx, cache, conf.MemoryMiB)
	if err != nil {
		cache.Close(ctx)
		return nil, nil, err
	}
	if conf.CacheDir != "" {
		signCache(conf.CacheDir) // after an error, the next start compiles again: slower, and just as right
	}
	return p, cache, nil
}

// output keeps the beginning and the end of a stream, where the first message and the final error are.
type output struct {
	headMax, tailMax int
	head, tail       []byte
	cut              bool
}

const cutMark = "\n[...]\n"

func (o *output) Write(p []byte) (int, error) {
	room := min(len(p), o.headMax-len(o.head))
	o.head = append(o.head, p[:room]...)
	rest := p[room:]
	if len(rest) > o.tailMax {
		rest, o.cut = rest[len(rest)-o.tailMax:], true
	}
	o.tail = append(o.tail, rest...)
	if len(o.tail) > 2*o.tailMax { // not at each write: a program may print byte by byte
		o.trim()
	}
	return len(p), nil
}

func (o *output) trim() {
	if extra := len(o.tail) - o.tailMax; extra > 0 {
		o.tail, o.cut = append(o.tail[:0], o.tail[extra:]...), true
	}
}

// String returns valid UTF-8 of at most headMax + tailMax + len(cutMark) bytes.
func (o *output) String() string {
	o.trim()
	parts := [][]byte{o.head, o.tail}
	separator := ""
	if o.cut {
		separator = cutMark
	}
	return strings.ToValidUTF8(string(bytes.Join(parts, []byte(separator))), "?")
}
