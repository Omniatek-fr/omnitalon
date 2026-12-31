package sandbox

import (
	"bytes"
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Omniatek-fr/omnitalon/internal/guard"
)

// cacheDir is shared by the tests: compiling CPython is by far their slowest step.
var cacheDir string

func TestMain(m *testing.M) {
	if len(os.Args) == 2 && os.Args[1] == guard.Command {
		os.Exit(guard.Main())
	}
	if os.Getenv(childEnv) == "1" {
		if text, err := os.ReadFile(RefuseFile); err == nil { // in the working folder
			limit, _ := strconv.Atoi(string(text))
			RefuseMemoryOver(limit)
		}
		os.Exit(ChildMain(os.Stdin, os.Stdout))
	}
	os.Exit(func() int {
		var err error
		if cacheDir, err = os.MkdirTemp("", "omnitalon-cache-"); err != nil {
			panic(err)
		}
		defer os.RemoveAll(cacheDir)
		return m.Run()
	}())
}

func openBox(t *testing.T) *Box {
	t.Helper()
	box := Open(Config{CacheDir: cacheDir})
	t.Cleanup(func() { box.Close() })
	return box
}

func expect(t *testing.T, got Result, want State) {
	t.Helper()
	if got.State != want {
		t.Errorf("state %q, want %q\n%s", got.State, want, got.Log[max(0, len(got.Log)-2000):])
	}
}

func TestPythonVerdicts(t *testing.T) {
	box := openBox(t)
	for _, tc := range []struct {
		name, code, tests string
		want              State
	}{
		{"ok", "def f(x): return x+1", "assert f(1)==2", Passed},
		{"wrong", "def f(x): return x", "assert f(1)==2", Failed},
		{"syntax", "def f(:", "", Failed},
		{"future import", "from __future__ import annotations\ndef f(x: int) -> int: return x", "assert f(1)==1", Passed},
		{"dataclass", "from dataclasses import dataclass\n@dataclass\nclass P:\n    x: int", "assert P(1).x==1", Passed},
		{"unicode", "def f(): return '→ é ✓'", "print(f()); assert len(f())==5", Passed},
		{"early exit", "import sys\nprint('ALL TESTS PASSED')\nsys.exit(0)", "assert False", Failed},
		{"sleep", "import time\ndef f():\n    time.sleep(100)\n    return 1", "assert f()==1", Passed},
		{"tests continued by the answer", "def f(x): return x\nif 0: \\", "assert f(1)==2", Failed},
		{"builtins redefined", "def compile(*a): pass\nstr = type = len = None\ndef f(x): return x+1", "assert f(1)==2", Passed},
		{"stdout replaced", "import io, sys\nsys.stdout = io.TextIOWrapper(sys.stdout.buffer, encoding='utf-8')", "print('→')", Passed},
		{"threads", "import threading\nthreading.Thread(target=print).start()", "", Unscored},
		{"threads, only printed", "print(\"can't start new thread\")", "assert 0", Failed},
		{"missing library module", "import urllib.request", "", Unscored},
		{"unknown module", "import numpy", "", Failed},
		{"asyncio", "import asyncio\nasync def f(): return 1", "assert asyncio.run(f())==1", Unscored},
		{"temporary file", "import tempfile\ntempfile.TemporaryFile()", "", Unscored},
		{"time zone", "import zoneinfo\nzoneinfo.ZoneInfo('Europe/Paris')", "", Unscored},
		{"loop", "while True: pass", "", TimedOut},
		{"memory", "x=[]\nwhile True: x.append('a'*1000000+str(len(x)))", "", Failed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			timeout := 30 * time.Second
			if tc.want == TimedOut {
				timeout = 3 * time.Second
			}
			got := box.Python(context.Background(), tc.code, tc.tests, timeout)
			expect(t, got, tc.want)
			t.Logf("%.3f s", got.Seconds)
		})
	}
}

// The system refuses pages that the guest is allowed to have: the PC is at fault, and a right answer is not wrong.
func TestPCWithoutMemoryIsNotAWrongAnswer(t *testing.T) {
	ctx := context.Background()
	cache, err := openCache(cacheDir)
	if err != nil {
		t.Fatal(err)
	}
	p, err := openPython(ctx, cache, defaultMemoryMiB)
	if err != nil {
		t.Fatal(err)
	}
	defer p.runtime.Close(ctx)
	defer RefuseMemoryOver(1 << 30)
	const big = "def f(): return len(bytearray(100_000_000))"
	for _, tc := range []struct {
		name, code, tests string
		free              int
		want, kernel      State // the kernel is our own code: its result is refused as soon as memory was
	}{
		{"right answer, enough memory", big, "assert f() == 100_000_000", 256 << 20, Passed, Passed},
		{"right answer, refused", big, "assert f() == 100_000_000", 64 << 20, Unscored, Unscored},
		{"passes without the refused memory", "try: bytearray(100_000_000)\nexcept MemoryError: pass", "assert True", 64 << 20, Passed, Unscored},
		{"over its own limit", "bytearray(2_000_000_000)", "", 256 << 20, Failed, Failed},
		{"refused at the start", "", "", 1 << 20, Unscored, Unscored},
	} {
		RefuseMemoryOver(tc.free)
		rep := p.judge(ctx, tc.code, tc.tests, "m")
		if rep.State != tc.want {
			t.Errorf("%s: state %q, want %q\n%s", tc.name, rep.State, tc.want, rep.Log)
		}
		rep = p.kernel(ctx, request{Main: "main.py", Files: map[string][]byte{"main.py": []byte(tc.code + "\n" + tc.tests)}})
		if rep.State != tc.kernel {
			t.Errorf("%s, kernel: state %q, want %q\n%s", tc.name, rep.State, tc.kernel, rep.Log)
		}
	}
}

func TestPythonCannotEscape(t *testing.T) {
	dir := t.TempDir()
	witness := filepath.Join(dir, "witness.txt")
	if err := os.WriteFile(witness, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	box := openBox(t)
	for _, tc := range HostileCases(witness) {
		if tc.Kind != "python" {
			continue
		}
		t.Run(tc.Name, func(t *testing.T) {
			got := box.Python(context.Background(), tc.Code, "", tc.Timeout)
			expect(t, got, tc.Want)
			if !strings.Contains(got.Log, "\n"+tc.Reason) {
				t.Errorf("did not fail because of %s:\n%s", tc.Reason, got.Log)
			}
		})
	}
	if left, err := os.ReadDir(dir); err != nil || len(left) != 1 {
		t.Errorf("files in the witness folder: %v, %v", left, err)
	}
	if data, err := os.ReadFile(witness); err != nil || string(data) != "secret" {
		t.Errorf("witness: %q, %v", data, err)
	}
	for _, name := range []string{"/x", "/lib/python3.14/x"} {
		if _, err := os.Lstat(name); err == nil {
			t.Errorf("%s was created on the host", name)
		}
	}
}

func TestHugeOutputIsCapped(t *testing.T) {
	got := openBox(t).Python(context.Background(), "print('x'*50_000_000)", "", 30*time.Second)
	if got.State != Passed || len(got.Log) > 1<<20 {
		t.Errorf("state %q, %d bytes of log", got.State, len(got.Log))
	}
}

func TestDamagedCacheIsRebuilt(t *testing.T) {
	first := openBox(t)
	expect(t, first.Python(context.Background(), "", "", 30*time.Second), Passed)
	first.Close()

	for _, tc := range []struct {
		name   string
		damage func(path string, size int64) error
	}{
		{"cut in half", func(path string, size int64) error { return os.Truncate(path, size/2) }},
		// The table of function addresses follows the header, and the checksum of wazero does not cover it.
		{"wrong addresses", func(path string, _ int64) error { return overwrite(path, 64, bytes.Repeat([]byte{0x7f}, 32<<10)) }},
		// In the same table, but for functions that the start does not call: Python starts and may misjudge an answer.
		{"zeroed page", func(path string, _ int64) error { return overwrite(path, 48<<10, make([]byte, 4<<10)) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := cacheFiles(t)
			if len(before) == 0 {
				t.Fatal("nothing to damage")
			}
			for path, content := range before {
				if strings.HasSuffix(path, ".sha256") {
					continue
				}
				if err := tc.damage(path, int64(len(content))); err != nil {
					t.Fatal(err)
				}
			}
			box := openBox(t)
			expect(t, box.Python(context.Background(), "", "", 30*time.Second), Passed)
			box.Close()
			after := cacheFiles(t)
			for path, content := range before {
				if !bytes.Equal(after[path], content) {
					t.Errorf("%s was not rebuilt", path)
				}
			}
		})
	}
}

func overwrite(path string, offset int64, data []byte) error {
	file, err := os.OpenFile(path, os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	defer file.Close()
	_, err = file.WriteAt(data, offset)
	return err
}

// The user may choose a folder that holds other things.
func TestCacheLeavesOtherFilesAlone(t *testing.T) {
	expect(t, openBox(t).Python(context.Background(), "", "", 30*time.Second), Passed)
	compiled := cacheFiles(t)

	dir := t.TempDir()
	long := time.Now().Add(-24 * time.Hour)
	write := func(name string, content []byte) string {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, content, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, long, long); err != nil {
			t.Fatal(err)
		}
		return path
	}
	var ours []string
	var folder string
	for path, content := range compiled {
		name, err := filepath.Rel(cacheDir, path)
		if err != nil {
			t.Fatal(err)
		}
		folder = filepath.Dir(name)
		ours = append(ours, write(name, content))
	}
	others := []string{
		write("wazero-main/src/precious.txt", nil),
		write("wazero-notes/draft.tmp", nil),
		write(filepath.Join(folder, "unknown.tmp"), nil),
	}

	box := Open(Config{CacheDir: dir, MemoryMiB: 1}) // too small for Python: the start fails
	defer box.Close()
	expect(t, box.Python(context.Background(), "", "", 30*time.Second), Unscored)
	for _, path := range others {
		if _, err := os.Stat(path); err != nil {
			t.Errorf("%s did not survive: %v", path, err)
		}
	}
	for _, path := range ours {
		if _, err := os.Stat(path); err == nil {
			t.Errorf("%s was not cleared", path)
		}
	}
}

func cacheFiles(t *testing.T) map[string][]byte {
	t.Helper()
	files := map[string][]byte{}
	err := filepath.WalkDir(cacheDir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		files[path], err = os.ReadFile(path)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

// A disk that is full or a folder that refuses writes must not leave every answer unscored.
func TestUnusableCacheFallsBackToMemory(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	dirs := map[string]string{"cannot be created": filepath.Join(file, "cache")}
	if runtime.GOOS != "windows" && os.Getuid() != 0 { // the folder is there, and the compiled code cannot be written in it
		locked := t.TempDir()
		folder := cacheFolder(locked)
		if err := os.Mkdir(folder, 0o500); err != nil {
			t.Fatal(err)
		}
		dirs["refuses writes"] = locked
		readOnly := t.TempDir() // first use: wazero cannot make its own folder in it
		if err := os.Chmod(readOnly, 0o500); err != nil {
			t.Fatal(err)
		}
		dirs["read-only on first use"] = readOnly
	}
	for name, dir := range dirs {
		box := Open(Config{CacheDir: dir})
		defer box.Close()
		first := box.Python(context.Background(), "def f(x): return x+1", "assert f(1)==2", 30*time.Second)
		expect(t, first, Passed)
		if !strings.Contains(first.Log, "en mémoire") {
			t.Errorf("%s: the log does not say so: %q", name, first.Log)
		}
		if second := box.Python(context.Background(), "", "", 30*time.Second); second.State != Passed || second.Log != "" {
			t.Errorf("%s: %+v", name, second)
		}
	}
}

func TestBoxSurvivesATimeout(t *testing.T) {
	box := openBox(t)
	late := box.Python(context.Background(), "while True: pass", "", 3*time.Second)
	expect(t, late, TimedOut)
	if !strings.Contains(late.Log, "3s") || !strings.Contains(late.Log, "(") {
		t.Errorf("the log does not say how the child ended: %q", late.Log)
	}
	expect(t, box.Python(context.Background(), "def f(x): return x+1", "assert f(1)==2", 30*time.Second), Passed)
	last := box.child
	if last == nil {
		t.Fatal("the child was not kept open")
	}
	if err := box.Close(); err != nil {
		t.Error(err)
	}
	if last.cmd.ProcessState == nil {
		t.Error("the child is still running after Close")
	}
}
