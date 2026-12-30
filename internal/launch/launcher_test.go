package launch

import (
	"context"
	"net"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"testing"
	"time"
)

func fakeServer(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "fakeserver")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	if out, err := exec.Command("go", "build", "-o", bin, "../engine/llamacpp/testdata/fakeserver").CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	return bin
}

func target(t *testing.T, bin, model string) Target {
	return Target{Model: model, Name: model, Server: bin,
		Config:   measureConfig(t, bin),
		Measured: []string{bin, "-m", bin, "--port", "21250", "--host", "127.0.0.1", "--alias", "omnitalon-1"}}
}

func TestLaunchOneAtATimeOnAStablePortAndStop(t *testing.T) {
	bin := fakeServer(t)
	l := &Launcher{Engine: LlamaCPP{}, LogPath: filepath.Join(t.TempDir(), "launch.log")}
	ctx := context.Background()
	a, err := l.Start(ctx, target(t, bin, "a/q4"))
	if err != nil {
		t.Fatal(err)
	}
	defer l.Stop()
	port := portOf(t, a.APIURL)
	if port < FirstPort || port > LastPort || !a.Running || a.ChatURL != "http://127.0.0.1:"+strconv.Itoa(port)+"/" {
		t.Fatalf("%+v", a)
	}
	if s := l.State(); !s.Running || s.Model != "a/q4" {
		t.Fatalf("%+v", s)
	}
	// A second model replaces the first and takes its port, or one before it that another program has just left (the tests of
	// other packages use this range): the first was stopped before the port was chosen.
	b, err := l.Start(ctx, target(t, bin, "b/q4"))
	if err != nil || portOf(t, b.APIURL) > port || b.Model != "b/q4" {
		t.Fatalf("%+v %v", b, err)
	}
	port = portOf(t, b.APIURL)
	if err := l.Stop(); err != nil {
		t.Fatal(err)
	}
	if s := l.State(); s.Running || s.Model != "" {
		t.Fatalf("%+v", s)
	}
	if c, err := net.DialTimeout("tcp", "127.0.0.1:"+strconv.Itoa(port), time.Second); err == nil {
		c.Close()
		t.Fatal("the port is still served")
	}
}

func TestADeadEngineIsNotReportedAsRunning(t *testing.T) {
	bin := fakeServer(t)
	l := &Launcher{Engine: LlamaCPP{}, LogPath: filepath.Join(t.TempDir(), "launch.log")}
	if _, err := l.Start(context.Background(), target(t, bin, "a/q4")); err != nil {
		t.Fatal(err)
	}
	p := l.current().proc.PID()
	killPID(t, p)
	deadline := time.Now().Add(5 * time.Second)
	for {
		if s := l.State(); !s.Running {
			if s.Fault == nil || s.Fault.Code != "engine.dies" {
				t.Fatalf("%+v", s)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("still running")
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func TestMissingFileAndNoFreePort(t *testing.T) {
	bin := fakeServer(t)
	l := &Launcher{Engine: LlamaCPP{}, LogPath: filepath.Join(t.TempDir(), "x.log")}
	tg := target(t, bin, "a")
	tg.Config.Files = []string{filepath.Join(t.TempDir(), "gone.gguf")}
	if _, err := l.Start(context.Background(), tg); err == nil {
		t.Fatal("missing model started")
	}
	l.Taken = func(int) bool { return true }
	if _, err := l.Start(context.Background(), target(t, bin, "a")); err == nil {
		t.Fatal("started without a port")
	}
}

func portOf(t *testing.T, url string) int {
	t.Helper()
	_, p, err := net.SplitHostPort(url[len("http://") : len(url)-len("/v1")])
	n, err2 := strconv.Atoi(p)
	if err != nil || err2 != nil {
		t.Fatal(url)
	}
	return n
}

func TestStartChecksBeforeStoppingTheRunningModel(t *testing.T) {
	bin := fakeServer(t)
	l := &Launcher{Engine: LlamaCPP{}, LogPath: filepath.Join(t.TempDir(), "launch.log")}
	ctx := context.Background()
	if _, err := l.Start(ctx, target(t, bin, "a/q4")); err != nil {
		t.Fatal(err)
	}
	defer l.Stop()
	bad := target(t, bin, "b/q4")
	bad.Config.Files = []string{filepath.Join(t.TempDir(), "missing.gguf")}
	if _, err := l.Start(ctx, bad); err == nil || !l.State().Running || l.State().Model != "a/q4" {
		t.Fatalf("a refused start stopped the running model: %v %+v", err, l.State())
	}
	l.Help = func(string) (string, error) { return "--port N\n--host H\n", nil }
	if _, err := l.Start(ctx, target(t, bin, "c/q4")); err == nil || l.State().Model != "a/q4" {
		t.Fatalf("an engine without --cors-origins was started: %v", err)
	}
	l.Help = func(string) (string, error) { return "  --cors-origins ORIGINS  allowed\n", nil }
	if _, err := l.Start(ctx, target(t, bin, "c/q4")); err != nil || l.State().Model != "c/q4" {
		t.Fatalf("%v %+v", err, l.State())
	}
}
