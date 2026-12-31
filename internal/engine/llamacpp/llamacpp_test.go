package llamacpp

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Omniatek-fr/omnitalon/internal/engine/proto"
	"github.com/Omniatek-fr/omnitalon/internal/guard"
)

const fullHelp = "--flash-attn --cache-ram --fit --reasoning [on|off|auto]"

// TestMain also plays the guard of the engines, on macOS.
func TestMain(m *testing.M) {
	if len(os.Args) == 2 && os.Args[1] == guard.Command {
		os.Exit(guard.Main())
	}
	os.Exit(m.Run())
}

func job() proto.Job {
	return proto.Job{ID: "j", Engine: proto.Engine{Kind: "llamacpp", ServerPath: "srv"}, Model: proto.Model{Path: "m.gguf"},
		Settings: proto.Settings{Ctx: 16384, Parallel: 1, Think: "off", Sampling: map[string]any{"temp": 0.7, "top_k": float64(20)},
			ExtraArgs: []string{"-ts", "1,0"}}}
}

func after(args []string, flag string) string {
	if i := slices.Index(args, flag); i >= 0 && i+1 < len(args) {
		return args[i+1]
	}
	return ""
}

func TestBuildArgsThinkOffAndSampling(t *testing.T) {
	a := BuildArgs(job(), 21250, fullHelp)
	if after(a, "--reasoning") != "off" || after(a, "--temp") != "0.7" || after(a, "--top-k") != "20" ||
		after(a, "-c") != "16384" || after(a, "--port") != "21250" || after(a, "-m") != "m.gguf" ||
		after(a, "--host") != "127.0.0.1" || after(a, "-ts") != "1,0" || !slices.Contains(a, "--fit") {
		t.Fatalf("args = %v", a)
	}
}

// Without "-lv 4", llama.cpp b13368 does not write "offloaded X/Y layers to GPU" nor the size of the buffers: where the model went stays unknown.
func TestBuildArgsAsksForPlacementLines(t *testing.T) {
	a := BuildArgs(job(), 21250, fullHelp+" -lv, --verbosity, --log-verbosity N")
	if after(a, "-lv") != "4" {
		t.Fatalf("args = %v", a)
	}
	j := job()
	j.Settings.ExtraArgs = []string{"-lv", "1"}
	a = BuildArgs(j, 21250, fullHelp+" --log-verbosity N")
	if i := slices.Index(a, "-lv"); i < 0 || a[i+1] != "4" || slices.Index(a[i+1:], "-lv") < 0 || a[i+1+slices.Index(a[i+1:], "-lv")+1] != "1" {
		t.Fatalf("the extra arguments must come after ours so that they win: %v", a)
	}
}

func TestBuildArgsSkipsUnknownFlags(t *testing.T) {
	a := BuildArgs(job(), 21250, "--flash-attn")
	if slices.Contains(a, "--fit") || slices.Contains(a, "--reasoning") || slices.Contains(a, "--cache-ram") {
		t.Fatalf("args = %v", a)
	}
}

func TestBuildArgsThinkAutoHasNoReasoningFlag(t *testing.T) {
	j := job()
	j.Settings.Think = "auto"
	if slices.Contains(BuildArgs(j, 1, fullHelp), "--reasoning") {
		t.Fatal("--reasoning must not be set on auto")
	}
}

func TestFreePortStaysInRange(t *testing.T) {
	for i := 0; i < 200; i++ {
		p, err := FreePort()
		if err != nil {
			t.Fatal(err)
		}
		if p < 21200 || p > 21999 {
			t.Fatalf("port hors de la plage : %d", p)
		}
	}
}

func withModel(t *testing.T, j proto.Job) proto.Job {
	t.Helper()
	j.Model.Path = filepath.Join(t.TempDir(), "m.gguf")
	if err := os.WriteFile(j.Model.Path, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	return j
}

func buildFake(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "fakeserver")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	if out, err := exec.Command("go", "build", "-o", bin, "./testdata/fakeserver").CombinedOutput(); err != nil {
		t.Fatalf("building the fake server: %v\n%s", err, out)
	}
	return bin
}

func TestStartFailureCarriesLogTail(t *testing.T) {
	j := withModel(t, job())
	j.Engine.ServerPath = buildFake(t)
	j.Settings.ExtraArgs = []string{"--mode", "crash"}
	_, err := Start(context.Background(), j, filepath.Join(t.TempDir(), "srv.log"))
	var se *StartError
	if !errors.As(err, &se) {
		t.Fatalf("erreur = %v", err)
	}
	if len(se.LogTail) != 40 || se.LogTail[39] != "line 60" || !strings.Contains(se.Error(), "line 60") {
		t.Fatalf("log = %d lines, last %q", len(se.LogTail), se.LogTail[len(se.LogTail)-1])
	}
}

func TestStartFailureWithoutLogSaysWhy(t *testing.T) {
	j := withModel(t, job())
	j.Engine.ServerPath = buildFake(t)
	j.Settings.ExtraArgs = []string{"--mode", "mute"}
	_, err := Start(context.Background(), j, filepath.Join(t.TempDir(), "srv.log"))
	if err == nil || !strings.Contains(err.Error(), "exit code 0x4") || !strings.Contains(err.Error(), "empty log") {
		t.Fatalf("erreur = %v", err)
	}
}

func TestFailureCodes(t *testing.T) {
	missing := &exitError{Code: int(missingDLL)}
	if got := classify(missing, nil); got != CodeVCRuntime {
		t.Errorf("missing Windows library: %s", got)
	}
	glibc := []string{"./llama-server: /lib/libc.so.6: version `GLIBC_2.38' not found (required by ./libggml-cuda.so)"}
	if got := classify(&exitError{Code: 1}, glibc); got != CodeGlibc {
		t.Errorf("old glibc: %s", got)
	}
	libstdcpp := []string{"/lib/libstdc++.so.6: version `GLIBCXX_3.4.30' not found"}
	dyld := []string{"  Referenced from: <7A6A308B> libllama-server-impl.dylib (built for macOS 13.3 which is newer than running OS)"}
	if got := classify(&exitError{Code: -1}, dyld); got != CodeMacOS {
		t.Fatal(got)
	}
	if got := classify(&exitError{Code: 1}, libstdcpp); got != CodeStart {
		t.Errorf("old libstdc++ is a plain start failure: %s", got)
	}
}

// Without the help, settings of the server would be forgotten silently.
func TestStartStopsWithoutHelp(t *testing.T) {
	j := withModel(t, job())
	j.Engine.ServerPath = buildFake(t)
	for mode, want := range map[string]string{"fail": "exit code 0x3\nhelp is broken", "empty": "empty answer"} {
		t.Setenv("FAKE_HELP", mode)
		s, err := Start(context.Background(), j, filepath.Join(t.TempDir(), "srv.log"))
		if err == nil {
			s.Stop()
		}
		if err == nil || !strings.Contains(err.Error(), "--help") || !strings.Contains(err.Error(), want) {
			t.Errorf("%s : erreur = %v", mode, err)
		}
	}
}

// A foreign server already holds the port and answers 200: ours, dead or mute, is not ready.
func TestForeignServerIsNotOurs(t *testing.T) {
	foreign := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"status":"ok","data":[{"id":"autre","aliases":["autre"]}]}`))
	}))
	defer foreign.Close()
	port := foreign.Listener.Addr().(*net.TCPAddr).Port
	bin := buildFake(t)
	for _, mode := range []string{"ok", "deaf"} {
		s, err := StartCommand(context.Background(), Command{Bin: bin, Args: []string{"--mode", mode, "--port", strconv.Itoa(port), "--alias", "le-notre"},
			LogPath: filepath.Join(t.TempDir(), "srv.log"), ReadyPath: "/health", Port: port, Alias: "le-notre"})
		if err == nil {
			s.Stop()
			t.Errorf("%s: the foreign server is taken for ours", mode)
		} else if mode == "deaf" && !strings.Contains(err.Error(), "another program answers") {
			t.Errorf("%s : erreur = %v", mode, err)
		}
	}
}

func TestStartThenStop(t *testing.T) {
	j := withModel(t, job())
	j.Engine.ServerPath = buildFake(t)
	j.Settings.ExtraArgs = []string{"--mode", "ok"}
	s, err := Start(context.Background(), j, filepath.Join(t.TempDir(), "srv.log"))
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.Get(s.BaseURL + "/health")
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("health : %v", err)
	}
	if !strings.Contains(s.Version, "13368") || len(s.CommandLine) == 0 {
		t.Fatalf("version = %q", s.Version)
	}
	if err := s.Stop(); err != nil {
		t.Fatal(err)
	}
	addr := strings.TrimPrefix(s.BaseURL, "http://")
	deadline := time.Now().Add(5 * time.Second)
	for {
		l, err := net.Listen("tcp", addr)
		if err == nil {
			l.Close()
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("port still taken after Stop: %v", err)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestStartMissingBinary(t *testing.T) {
	j := job()
	j.Engine.ServerPath = filepath.Join(t.TempDir(), "absent")
	_, err := Start(context.Background(), j, filepath.Join(t.TempDir(), "srv.log"))
	var se *StartError
	if !errors.As(err, &se) {
		t.Fatalf("erreur = %v", err)
	}
}

func TestStartMissingModel(t *testing.T) {
	j := job()
	j.Engine.ServerPath = buildFake(t)
	_, err := Start(context.Background(), j, filepath.Join(t.TempDir(), "srv.log"))
	var se *StartError
	if !errors.As(err, &se) || !strings.Contains(se.Reason, "model not found") {
		t.Fatalf("erreur = %v", err)
	}
}

func TestBuildArgsThinkOffFallsBackToBudget(t *testing.T) {
	a := BuildArgs(job(), 1, "--flash-attn --reasoning-budget N")
	if slices.Contains(a, "--reasoning") || after(a, "--reasoning-budget") != "0" {
		t.Fatalf("args = %v", a)
	}
}

func startFake(t *testing.T, j proto.Job, extra ...string) (*Server, error) {
	t.Helper()
	j = withModel(t, j)
	j.Engine.ServerPath = buildFake(t)
	j.Settings.ExtraArgs = append([]string{"--mode", "ok"}, extra...)
	return Start(context.Background(), j, filepath.Join(t.TempDir(), "srv.log"))
}

// The server answers on this PC only, whatever the extra arguments say: the last occurrence of an option wins.
func TestExtraArgumentsCannotOpenTheServer(t *testing.T) {
	j := job()
	j.Settings.ExtraArgs = []string{"--cors-origins", "*", "--host", "0.0.0.0", "--port", "80", "-m", "other.gguf"}
	a := BuildArgs(j, 21250, fullHelp)
	last := func(flag string) string {
		for i := len(a) - 2; i >= 0; i-- {
			if a[i] == flag {
				return a[i+1]
			}
		}
		return ""
	}
	if last("--cors-origins") != "localhost" || last("--host") != "127.0.0.1" || last("--port") != "21250" || last("-m") != "m.gguf" {
		t.Fatalf("args = %v", a)
	}
}

func TestStartCarriesTheOriginsOption(t *testing.T) {
	args := filepath.Join(t.TempDir(), "args")
	t.Setenv("FAKE_ARGS", args)
	s, err := startFake(t, job(), "--cors-origins", "*")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Stop()
	b, _ := os.ReadFile(args)
	lines := strings.Split(string(b), "\n")
	last := slices.Index(lines, "--cors-origins")
	for k, l := range lines {
		if l == "--cors-origins" {
			last = k
		}
	}
	if last < 0 || lines[last+1] != "localhost" || slices.Index(lines, "*") < 0 || slices.Index(lines, "*") > last {
		t.Fatalf("the origins option of the extra arguments must not be the last one: %v", lines)
	}
}

// An engine that does not know --cors-origins would answer to any web page: it is refused.
func TestForeignPageIsRefused(t *testing.T) {
	t.Setenv("FAKE_HELP", "nocors")
	s, err := startFake(t, job())
	if err == nil {
		s.Stop()
		t.Fatal("an engine without --cors-origins must be refused")
	}
	var se *StartError
	if !errors.As(err, &se) || se.Code != CodeStart || !strings.Contains(se.Reason, "--cors-origins") {
		t.Fatalf("error = %v", err)
	}
}

func TestKeepMiBBecomesFitTarget(t *testing.T) {
	j := job()
	j.Settings.KeepMiB = 1536
	if a := BuildArgs(j, 1, fullHelp+" --fit-target MiB"); after(a, "--fit-target") != "1536" {
		t.Fatalf("args = %v", a)
	}
	if a := BuildArgs(job(), 1, fullHelp+" --fit-target MiB"); slices.Contains(a, "--fit-target") {
		t.Fatal("no margin asked, none set")
	}
	if a := BuildArgs(j, 1, fullHelp); slices.Contains(a, "--fit-target") {
		t.Fatal("an engine that does not list the option does not get it")
	}
	j.Settings.KeepMiB = -1
	if a := BuildArgs(j, 1, fullHelp+" --fit-target MiB"); slices.Contains(a, "--fit-target") {
		t.Fatal("an unknown margin (-1) sets nothing")
	}
}

func TestPortRanges(t *testing.T) {
	for range 100 {
		p, err := LaunchPorts.Free()
		if err != nil || p < 21110 || p > 21119 {
			t.Fatalf("launch port %d %v", p, err)
		}
	}
	j := withModel(t, job())
	j.Engine.ServerPath = buildFake(t)
	j.Settings.ExtraArgs = []string{"--mode", "ok"}
	s, err := StartIn(context.Background(), j, filepath.Join(t.TempDir(), "srv.log"), LaunchPorts)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Stop()
	port, _ := strconv.Atoi(s.BaseURL[strings.LastIndex(s.BaseURL, ":")+1:])
	if port < 21110 || port > 21119 {
		t.Fatalf("the launched model must use 21110-21119: %s", s.BaseURL)
	}
}

// What the server really loaded: the context from /v1/models (--fit can lower it), the layers from the log.
func TestInfo(t *testing.T) {
	j := job()
	j.Settings.Ctx = 256
	s, err := startFake(t, j)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Stop()
	if got := s.Info(context.Background()); got != (Info{Ctx: 256, CtxTrain: 4096, CardLayers: 5, TotalLayers: 5}) {
		t.Fatalf("info = %+v", got)
	}
	s.Stop()
	if got := s.Info(context.Background()); got.Ctx != -1 || got.CtxTrain != -1 {
		t.Fatalf("an unreadable value is -1, never 0: %+v", got)
	}
}
