package instance

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Omniatek-fr/omnitalon/internal/fault"
	"github.com/Omniatek-fr/omnitalon/internal/server"
	"github.com/Omniatek-fr/omnitalon/internal/server/servertest"
)

// TestMain also plays the program: started with a folder, it does what cmd/omnitalon does.
func TestMain(m *testing.M) {
	if dir := os.Getenv("OMNITALON_TEST_START"); dir != "" {
		if err := program(dir); err != nil {
			fmt.Println("ERROR", err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func program(dir string) error {
	ctx := context.Background()
	lock, running, err := Acquire(ctx, dir)
	if err != nil {
		return err
	} else if lock == nil {
		fmt.Println("OPEN", running.URL())
		return nil
	}
	defer lock.Release()
	fmt.Println("LOCKED")
	time.Sleep(300 * time.Millisecond) // a slow start: the second one has to wait
	srv, err := server.New(servertest.New(servertest.Fresh), 0, func(address, token string) error {
		return lock.Publish(State{Address: address, Token: token})
	})
	if err != nil {
		return err
	}
	fmt.Println("SERVING", srv.Address())
	return srv.Run(ctx)
}

// launch starts the program and returns its lines.
func launch(t *testing.T, dir string) (*exec.Cmd, *bufio.Scanner) {
	t.Helper()
	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(), "OMNITALON_TEST_START="+dir)
	cmd.Stderr = os.Stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	return cmd, bufio.NewScanner(out)
}

func line(t *testing.T, out *bufio.Scanner, prefix string) string {
	t.Helper()
	out.Scan()
	rest, ok := strings.CutPrefix(out.Text(), prefix)
	if !ok {
		t.Fatalf("line %q, want %q", out.Text(), prefix)
	}
	return strings.TrimSpace(rest)
}

func openPage(t *testing.T, url string) int {
	t.Helper()
	origin, token, _ := strings.Cut(url, "/#t=")
	req, _ := http.NewRequest("POST", origin+"/api/v1/session", strings.NewReader(`{"token":"`+token+`"}`))
	req.Header.Set("Origin", origin)
	req.Header.Set("Content-Type", "application/json")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	return res.StatusCode
}

func TestTwoPrograms(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "omnitalon")
	first, out := launch(t, dir)
	line(t, out, "LOCKED")
	_, second := launch(t, dir) // while the first one is starting
	url := line(t, second, "OPEN ")
	address := line(t, out, "SERVING ")
	if !strings.HasPrefix(url, "http://"+address+"/#t=") {
		t.Fatalf("the second start opens %s, the first one serves %s", url, address)
	}
	if status := openPage(t, url); status != 204 {
		t.Fatalf("page of the second start: %d", status)
	}
	if info, err := os.Stat(filepath.Join(dir, stateName)); err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Errorf("state file: %v %v", info, err)
	}
	_, third := launch(t, dir)
	if status := openPage(t, line(t, third, "OPEN ")); status != 204 {
		t.Errorf("page of the third start: %d, each start needs a new token", status)
	}

	// Killed: the lock is free, and the state it left is not believed.
	first.Process.Kill()
	first.Wait()
	next, out := launch(t, dir)
	line(t, out, "LOCKED")
	if _, err := readState(dir); err == nil {
		t.Error("the state of the killed program is still there")
	}
	line(t, out, "SERVING ")

	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	if err := Stop(ctx, dir); err != nil {
		t.Fatalf("stop: %v", err)
	}
	if err := next.Wait(); err != nil {
		t.Errorf("the program asked to stop ended with %v", err)
	}
	if err := Stop(ctx, dir); err != nil {
		t.Errorf("stop without a program: %v", err)
	}
}

// The user opens the program again right after "Quit": the first one no longer answers and still stops its engine.
func TestStartWhileTheOtherEnds(t *testing.T) {
	dir := t.TempDir()
	first, err := acquire(dir)
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	if err := first.Publish(State{Address: listener.Addr().String(), Token: "t"}); err != nil {
		t.Fatal(err)
	}
	listener.Close()
	const ending = 500 * time.Millisecond
	begin := time.Now()
	time.AfterFunc(ending, first.Release)
	lock, running, err := Acquire(t.Context(), dir)
	if err != nil || lock == nil {
		t.Fatalf("after %v: lock %v, state %+v, %v", time.Since(begin), lock, running, err)
	}
	defer lock.Release()
	if took := time.Since(begin); took < ending || took > ending+5*time.Second {
		t.Errorf("started after %v", took)
	}
}

func TestStopNeverStarted(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "omnitalon")
	if err := Stop(t.Context(), dir); err != nil {
		t.Error(err)
	}
	if _, err := os.Stat(dir); err == nil {
		t.Error("stop created the folder")
	}
}

func TestStopDoesNotKill(t *testing.T) {
	dir := t.TempDir()
	lock, err := acquire(dir) // a program that never answers
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Release()
	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	if err := Stop(ctx, dir); fault.Of(err) == nil || fault.Of(err).Code != "instance.running" {
		t.Errorf("stop: %v", err)
	}
}

func TestPurgeCaches(t *testing.T) {
	dir := t.TempDir()
	write := func(path string) {
		t.Helper()
		os.MkdirAll(filepath.Dir(path), 0o700)
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, build := range []string{"0.1.0", "0.2.0"} {
		folder, err := CacheDir(dir, build)
		if err != nil {
			t.Fatal(err)
		}
		write(filepath.Join(folder, "wazero", "module"))
	}
	users := filepath.Join(dir, cacheRoot, "photos", "a.jpg")
	write(users)
	elsewhere := filepath.Join(t.TempDir(), "elsewhere")
	write(filepath.Join(elsewhere, cacheMark))
	if err := os.Symlink(elsewhere, filepath.Join(dir, cacheRoot, "link")); err != nil && runtime.GOOS != "windows" {
		t.Fatal(err)
	}
	if err := PurgeCaches(dir, "0.2.0"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, cacheRoot, "0.1.0")); err == nil {
		t.Error("the cache of the older build is still there")
	}
	for _, path := range []string{filepath.Join(dir, cacheRoot, "0.2.0", "wazero", "module"), users, filepath.Join(elsewhere, cacheMark)} {
		if _, err := os.Stat(path); err != nil {
			t.Error(err)
		}
	}
	for _, build := range []string{"", "..", "a/b", `a\b`} {
		if _, err := CacheDir(dir, build); err == nil {
			t.Errorf("build %q accepted", build)
		}
	}
}

func TestWaitIdle(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		begin := time.Now()
		used := begin.Add(25 * time.Minute)
		if !WaitIdle(t.Context(), func() bool { return time.Now().Before(used) }) {
			t.Fatal("ended by the context")
		}
		if idle := time.Since(used); idle < idleLimit-idleEvery || idle > idleLimit+idleEvery {
			t.Errorf("ended %v after the last use", idle)
		}
	})
}

// A start that is refused leaves the state of the program that runs.
func TestStateOfTheOwnerStays(t *testing.T) {
	dir := t.TempDir()
	owner, err := acquire(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Release()
	if err := owner.Publish(State{Address: "127.0.0.1:1", Token: "t"}); err != nil {
		t.Fatal(err)
	}
	if _, err := acquire(dir); err == nil || fault.Of(err).Code != "instance.running" {
		t.Errorf("a second program: %v", err)
	}
	if s, err := readState(dir); err != nil || s.Token != "t" {
		t.Errorf("%+v %v", s, err)
	}
}
