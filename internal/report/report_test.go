package report

import (
	"context"
	"log"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"testing"
	"time"

	"github.com/Omniatek-fr/omnitalon/internal/hardware"
	"github.com/Omniatek-fr/omnitalon/internal/share"
)

// Every name here is invented.

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestProgramsOfTheUserAreHidden(t *testing.T) {
	n := &notes{}
	n.understood(hardware.Machine{
		Cards:    []hardware.Card{{Name: "Invented Card", Kind: hardware.Dedicated, TotalMiB: 8192, FreeMiB: 1000}},
		Programs: []hardware.Program{{Name: "ollama.exe", UsedMiB: 4000}, {Name: "secret-game.exe", UsedMiB: 3000}},
	})
	if text := n.text(); strings.Contains(text, "secret-game") || strings.Count(text, "ollama.exe") != 2 || strings.Count(text, "(another program)") != 2 {
		t.Errorf("got\n%s", text)
	}
}

// Lines of llama-server b13368, with what a user could have written. The last ones are those of a card that fails.
func TestLogOfTheLaunchedModelQuotesNoChat(t *testing.T) {
	text := `0.00.011.508 I srv  llama_server: initializing ...
0.00.894.786 W llama_context: n_ctx_seq (256) > n_ctx_train (128) -- possible training context overflow
0.00.977.186 I srv  server_on_li: listening on http://127.0.0.1:21110
0.02.216.573 I slot print_timing: id  0 | task 0 | prompt eval time =     278.02 ms /    62 tokens (    4.48 ms per token,   223.01 tokens per second)
0.02.249.643 W srv    operator(): got exception: {"error":{"code":400,"message":"syntax error while parsing value; last read: '\"my private letter'"}}
0.03.000.000 W common_chat_peg_parse: unparsed peg-native output: Dear private friend,
ggml said my private friend
error: my private error
main.c:12: my private code
0.03.050.000 W my private words
0.03.100.000 W slot update_slots: id  0 | task 3 | old: ...  | my private diary
0.04.000.000 E ggml_metal_synchronize: error: command buffer 0 failed with status 5
0.04.000.001 E error: Insufficient Memory (00000008:kIOGPUCommandBufferCallbackErrorOutOfMemory)
/Users/runner/work/llama.cpp/ggml/src/ggml-metal/ggml-metal-context.m:273: failed
0   libggml-base.0.dylib                0x0000000104f3c2a8 ggml_print_backtrace + 276
`
	dir := t.TempDir()
	path := filepath.Join(dir, "launch.log")
	write(t, path, text)
	long := filepath.Join(dir, "long.log") // the end alone has no "listening"
	write(t, long, strings.Repeat("0.00.000.001 I llama_model_loader: loaded meta data\n", 200)+text[strings.Index(text, "0.02.216"):])
	for name, got := range map[string]string{"short": engineLog(path, 1<<20, true), "long": engineLog(long, 3000, true)} {
		if strings.Contains(got, "private") {
			t.Errorf("%s: a chat is quoted:\n%s", name, got)
		}
		for _, want := range []string{"223.01 tokens per second", "0.02.249.643 W srv    operator(): (left out", "status 5", "Insufficient Memory", "ggml-metal-context.m:273: failed", "ggml_print_backtrace + 276"} {
			if !strings.Contains(got, want) {
				t.Errorf("%s: no %q in\n%s", name, want, got)
			}
		}
	}
	if tail := strings.Join(EngineTail(path, true, 2), "\n"); !strings.HasSuffix(tail, "+ 276") || strings.Count(tail, "\n") != 1 {
		t.Errorf("last lines: %s", tail)
	}
	write(t, long, strings.Repeat("0.03.050.000 W x\n", 2000)+"0.04.000.000 I srv  update_slots: the end\n") // what replaces a line may be longer
	if got := engineLog(long, 3000, true); len(got) > 3000 || !strings.HasSuffix(got, "the end") {
		t.Errorf("%d bytes, end %q", len(got), got[max(0, len(got)-60):])
	}
	if got := engineLog(path, 1<<20, false); got != text {
		t.Errorf("the log of a trial is changed:\n%s", got)
	}
}

func TestLogIsMaskedAndBounded(t *testing.T) {
	defer log.SetOutput(log.Writer())
	dir := t.TempDir()
	LogTo(dir, "test", []string{"try", "--data", "/srv/zoe", "--out=zoe", "--json=/srv/zoe/x", "--model", "/srv/zoe/Letters.GGUF", "--need", "chat"}, false)
	first := programLog(dir, 1<<20)
	if !strings.Contains(first, "start of omnitalon test") || !strings.Contains(first, `"--need" "chat"`) || strings.Contains(first, "zoe") {
		t.Errorf("first line: %s", first)
	}
	log.Printf("cannot open %s\nsecond line", filepath.Join(dir, "engine.log"))
	if text := programLog(dir, 1<<20); !strings.Contains(text, "cannot open <data>") || !strings.Contains(text, "\n    second line") {
		t.Errorf("%s", text)
	}
	defer func(n int64) { maxFile = n }(maxFile)
	maxFile = 20_000
	for range 600 {
		log.Print(strings.Repeat("0123456789abcdef ", 6))
	}
	for _, name := range []string{logName, oldName} {
		if info, err := os.Stat(filepath.Join(dir, name)); err != nil || info.Size() > maxFile {
			t.Errorf("%s: %v %v", name, info, err)
		}
	}
	if text := programLog(dir, 10_000); len(text) > 10_000 || len(text) < 9_000 {
		t.Errorf("the end of the log has %d bytes", len(text))
	}
}

// A crash is written by Go in a file that the next start reads.
func TestCrashOfTheProgramBefore(t *testing.T) {
	defer log.SetOutput(log.Writer())
	dir := t.TempDir()
	write(t, filepath.Join(dir, crashName), "panic: invented\ngoroutine 1 [running]:\n")
	log.SetOutput(&file{path: filepath.Join(dir, logName)})
	defer debug.SetCrashOutput(nil, debug.CrashOptions{}) // Windows does not delete an open file
	if text := programLog(dir, 1<<20); !strings.Contains(text, "panic: invented") {
		t.Errorf("before the next start: %s", text)
	}
	keepCrashes(filepath.Join(dir, crashName))
	if text := programLog(dir, 1<<20); !strings.Contains(text, "panic: invented") {
		t.Errorf("%s", text)
	}
	if info, err := os.Stat(filepath.Join(dir, crashName)); err != nil || info.Size() != 0 {
		t.Errorf("%v %v", info, err)
	}
}

// What does not end or fails is said, and does not take the rest away.
func TestBuildEndsWhateverHappens(t *testing.T) {
	stuck := make(chan struct{})
	defer close(stuck)
	begin := time.Now()
	text := within(context.Background(), 50*time.Millisecond, func(_ context.Context, n *notes) { n.add("first words"); <-stuck })
	if !strings.Contains(text, "first words") || !strings.Contains(text, "error: not finished") || time.Since(begin) > 5*time.Second {
		t.Errorf("after %v: %s", time.Since(begin), text)
	}
	if text = within(context.Background(), time.Second, func(context.Context, *notes) { panic("invented") }); !strings.Contains(text, "error: panic: invented") {
		t.Errorf("%s", text)
	}

	dir := t.TempDir()
	home := `C:\Users\Zoé Lormont`
	for _, name := range []string{logName, oldName, "engine.log", "launch.log"} {
		write(t, filepath.Join(dir, name), strings.Repeat("Zoé Lormont on SALON-ZL opened "+home+`\x.gguf`+"\x00\xff\n", 40_000))
	}
	write(t, filepath.Join(dir, "Letters to my lawyer.odt"), "")
	invented := hardware.Machine{OS: "windows"}
	text = Build(context.Background(), Source{Dir: dir, Version: "test", Invented: &invented, StoreErr: os.ErrInvalid,
		Mask: share.Masker{Homes: []string{home}, Users: []string{"Zoé Lormont", "Zoé", "Lormont"}, Hosts: []string{"SALON-ZL"}}})
	if len(text) > maxText+100 || len(text) < 200_000 {
		t.Errorf("%d bytes", len(text))
	}
	for _, want := range []string{"[FR]", "[EN]", "omnitalon test, ", "error: the database cannot be read: invalid argument", "  1 other names", `opened <home>\x.gguf`, "######## LOG OF THE LAUNCHED MODEL"} {
		if !strings.Contains(text, want) {
			t.Errorf("no %q", want)
		}
	}
	for _, private := range []string{"Zoé", "Lormont", "SALON", "lawyer", "\x00"} {
		if strings.Contains(text, private) {
			t.Errorf("%q is in the report", private)
		}
	}
}

func TestSaveFindsAFolderAndReplacesNothing(t *testing.T) {
	desktop, now := t.TempDir(), time.Date(2027, 1, 5, 18, 42, 0, 0, time.UTC)
	places := []string{"", filepath.Join(desktop, "no such folder"), desktop}
	first, err1 := saveIn(places, "one é", now)
	second, err2 := saveIn(places, "two", now)
	if err1 != nil || err2 != nil || first != filepath.Join(desktop, "omnitalon-report-2027-01-05-1842.txt") || second == first {
		t.Fatalf("%s %v, %s %v", first, err1, second, err2)
	}
	if b, _ := os.ReadFile(first); string(b) != bom+"one é" {
		t.Errorf("%q", b)
	}
	if _, err := saveIn(places[:2], "x", now); err == nil {
		t.Error("nowhere to write, and no error")
	}

	home := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", home)
	write(t, filepath.Join(home, "user-dirs.dirs"), "# comment\nXDG_DOWNLOAD_DIR=\"$HOME/Téléchargements\"\n")
	if d := userFolder("/home/x", "XDG_DOWNLOAD_DIR", "Downloads"); d != "/home/x/Téléchargements" {
		t.Error(d)
	}
	if d := userFolder("/home/x", "XDG_DESKTOP_DIR", "Desktop"); filepath.ToSlash(d) != "/home/x/Desktop" {
		t.Error(d)
	}
}
