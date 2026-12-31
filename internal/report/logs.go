package report

import (
	"errors"
	"io"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"runtime/debug"
	"slices"
	"strings"
	"sync"

	"github.com/Omniatek-fr/omnitalon/internal/share"
)

const (
	logName   = "omnitalon.log"
	oldName   = "omnitalon.old.log"
	crashName = "crash.log" // what Go writes when a goroutine panics: read, then emptied, at the next start
)

// Logs are the files of every log, for the uninstaller.
var Logs = []string{logName, oldName, crashName, "engine.log", "launch.log"}

const maxMessage = 16 << 10

// maxFile is the size of the log: then it becomes the old one, and there is one old one. A variable for the tests.
var maxFile int64 = 2 << 20

// LogTo sends the log of the program to its file, masked, and writes the first line: what starts, on what. crashes also keeps
// what a panic says, in a file that stays open until the end of the program.
func LogTo(dir, version string, args []string, crashes bool) {
	mask := share.Here()
	mask.Data = dir
	log.SetOutput(&file{path: filepath.Join(dir, logName), mask: mask})
	if crashes {
		keepCrashes(filepath.Join(dir, crashName))
	}
	log.Printf("start of omnitalon %s, %s/%s, %d threads, process %d, %q", version, runtime.GOOS, runtime.GOARCH, runtime.NumCPU(), os.Getpid(), withoutPaths(args))
}

func keepCrashes(path string) {
	if b, err := os.ReadFile(path); err == nil && len(b) > 0 {
		log.Printf("the program before stopped on its own:\n%s", b)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err == nil {
		err = errors.Join(debug.SetCrashOutput(f, debug.CrashOptions{}), f.Close())
	}
	if err != nil {
		log.Printf("panics are not kept: %v", err)
	}
}

// file is opened for each message: it can be renamed, read or deleted at any time, and nothing is lost when the program is killed.
type file struct {
	path string
	mask share.Masker
	mu   sync.Mutex
}

func (f *file) Write(message []byte) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	text := f.mask.Mask(strings.ReplaceAll(clean(strings.TrimSpace(string(message))), "\n", "\n    "))
	if len(text) > maxMessage {
		text = strings.ToValidUTF8(text[:maxMessage/4]+"\n(...)\n"+text[len(text)-maxMessage*3/4:], "")
	}
	text += "\n"
	if info, err := os.Stat(f.path); err == nil && info.Size()+int64(len(text)) > maxFile {
		old := filepath.Join(filepath.Dir(f.path), oldName)
		os.Remove(old)
		os.Rename(f.path, old)
	}
	out, err := os.OpenFile(f.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return 0, err
	}
	_, err = out.WriteString(text)
	return len(message), errors.Join(err, out.Close())
}

// withoutPaths leaves in the log the options of a command, and not the files that they name.
func withoutPaths(args []string) []string {
	out := slices.Clone(args)
	for i, a := range out {
		name, value, joined := strings.Cut(a, "=")
		switch {
		case joined && strings.ContainsAny(value, `/\`) && slices.Contains(withPath, strings.TrimLeft(name, "-")):
			out[i] = name + "=(path)"
		case i > 0 && slices.Contains(withPath, strings.TrimLeft(out[i-1], "-")):
			out[i] = "(path)"
		case strings.HasSuffix(strings.ToLower(a), ".gguf"):
			out[i] = "(file)"
		}
	}
	return out
}

var withPath = []string{"data", "json", "out"}

// programLog is the end of the log, and of the one before when the first is short.
func programLog(dir string, limit int64) string {
	text, _, err := ends(filepath.Join(dir, logName), 0, limit)
	if err != nil {
		text = "error: " + errorText(err)
	}
	if left := limit - int64(len(text)); left > limit/4 {
		if old, _, err := ends(filepath.Join(dir, oldName), 0, left); err == nil {
			text = old + "\n" + text
		}
	}
	if crash, _, err := ends(filepath.Join(dir, crashName), 0, 64<<10); err == nil && crash != "" { // no start has moved it since
		text = "the program stopped on its own:\n" + crash + "\n\n" + text
	}
	return orNone(text, "empty")
}

// engineLog is the start of a log of llama-server, where it says what it found and where it put the model, and its end. used
// takes out what may quote a chat.
func engineLog(path string, limit int64, used bool) string {
	head, tail, err := ends(path, limit/3, limit*2/3)
	if errors.Is(err, os.ErrNotExist) {
		return "none: this engine was never started"
	} else if err != nil {
		return "error: " + errorText(err)
	}
	if used {
		lines, serving := withoutChats(head, false)
		head = lines
		tail, _ = withoutChats(tail, serving || tail != "")
	}
	if tail != "" {
		head += "\n(...)\n" + tail
	}
	return orNone(head, "empty")
}

// ends reads the first and the last bytes of a file, in whole lines. A file that is shorter comes whole in one of the two: the
// first, or the last when first is 0.
func ends(path string, first, last int64) (head, tail string, err error) {
	f, err := os.Open(path)
	if err != nil {
		return "", "", err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return "", "", err
	}
	read := func(from, size int64) (string, error) {
		b, err := io.ReadAll(io.NewSectionReader(f, from, size))
		return string(b), err
	}
	if info.Size() <= first+last {
		head, err = read(0, first+last)
		return head, "", err
	}
	if tail, err = read(info.Size()-last, last); err != nil {
		return "", "", err
	}
	if at := strings.IndexByte(tail, '\n'); at >= 0 {
		tail = tail[at+1:]
	}
	if first == 0 {
		return tail, "", nil
	}
	head, err = read(0, first)
	if at := strings.LastIndexByte(head, '\n'); at >= 0 {
		head = head[:at]
	}
	return head, tail, err
}

var (
	serving = regexp.MustCompile(`listening on `)
	stamped = regexp.MustCompile(`^(\d+(?:\.\d+){2,} [A-Z] )(.*)$`)
	// neverQuotes are the messages of llama-server b13368 that hold only numbers and names of its own, and those of the cards. Read
	// in its sources: "got exception" quotes the request, "unparsed output" the answer, and the slots can write their tokens.
	neverQuotes = regexp.MustCompile(`^(?:ggml|llama_|llm_|graph_|~llama|common_memory|common_fit|main:|error: |slot +(?:print_timing|release|launch_slot_|select): |srv +(?:update_slots|server_on_li|server_run_i|load_model|llama_server|init): )`)
	aborted     = regexp.MustCompile(`^(?:\S+\.(?:c|cc|cpp|h|hpp|m|mm|cu|metal|comp):\d+: |ggml_|GGML_|error: |WARNING: |libc\+\+abi: |terminate called )`)
)

// withoutChats keeps, once the server answers requests, the lines that cannot quote one. Of the others, only the origin stays.
func withoutChats(text string, answers bool) (string, bool) {
	var out []string
	for line := range strings.Lines(text) {
		line = strings.TrimRight(line, "\r\n")
		if !answers {
			answers = serving.MatchString(line)
			out = append(out, line)
			continue
		}
		m := stamped.FindStringSubmatch(line)
		switch {
		case m == nil:
			if aborted.MatchString(line) {
				out = append(out, line)
			}
		case neverQuotes.MatchString(m[2]):
			out = append(out, line)
		default:
			origin, _, _ := strings.Cut(m[2], ":")
			out = append(out, m[1]+origin+": (left out: it may quote a chat)")
		}
	}
	return strings.Join(out, "\n"), answers
}
