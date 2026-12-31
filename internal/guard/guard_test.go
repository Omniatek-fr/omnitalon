//go:build !windows

package guard

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestMain also plays the guard, and the program that starts an engine and is killed.
func TestMain(m *testing.M) {
	switch {
	case len(os.Args) == 2 && os.Args[1] == Command:
		os.Exit(Main())
	case os.Getenv("OMNITALON_TEST_PROGRAM") != "":
		_, group, _, err := engine()
		fmt.Println(group, err)
		time.Sleep(time.Hour)
	}
	os.Exit(m.Run())
}

// engine is a shell that ignores what a terminal sends, and its child: both belong to the group.
func engine() (cmd *exec.Cmd, group int, end func(), err error) {
	if group, end, err = Start(); err != nil {
		return nil, 0, nil, err
	}
	cmd = exec.Command("/bin/sh", "-c", "trap '' HUP INT TERM; sleep 600 & echo; wait")
	cmd.SysProcAttr = Join(group)
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, 0, nil, err
	}
	if err = cmd.Start(); err == nil {
		_, err = out.Read(make([]byte, 1)) // its child is there
	}
	return cmd, group, end, err
}

// empty waits until no program of the group runs.
func empty(t *testing.T, group int) {
	t.Helper()
	for range 100 {
		out, err := exec.Command("ps", "-A", "-o", "pgid=,stat=").Output()
		if err != nil {
			t.Fatal(err)
		}
		alive := false
		for _, line := range strings.Split(string(out), "\n") {
			f := strings.Fields(line)
			alive = alive || len(f) == 2 && f[0] == fmt.Sprint(group) && !strings.HasPrefix(f[1], "Z")
		}
		if !alive {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	syscall.Kill(-group, syscall.SIGKILL)
	t.Fatal("something still runs in the group")
}

func TestKilledProgram(t *testing.T) {
	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(), "OMNITALON_TEST_PROGRAM=1")
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	line, _ := bufio.NewReader(out).ReadString('\n')
	var group int
	if n, _ := fmt.Sscanf(line, "%d <nil>", &group); n != 1 || group <= 1 {
		cmd.Process.Kill()
		t.Fatalf("the program says %q", line)
	}
	for _, s := range []syscall.Signal{syscall.SIGHUP, syscall.SIGINT, syscall.SIGTERM} {
		syscall.Kill(group, s) // the guard alone: it must stay
	}
	time.Sleep(100 * time.Millisecond)
	if err := syscall.Kill(-group, 0); err != nil {
		t.Fatalf("nothing runs before the end: %v", err)
	}
	cmd.Process.Kill()
	cmd.Wait()
	empty(t, group)
}

func TestEnd(t *testing.T) {
	cmd, group, end, err := engine()
	if err != nil {
		t.Fatal(err)
	}
	end()
	cmd.Wait()
	empty(t, group)
	if err := syscall.Kill(group, 0); err != syscall.ESRCH {
		t.Errorf("the guard stays: %v", err)
	}
}

// Nothing starts without its guard.
func TestDeadGuard(t *testing.T) {
	group, end, err := Start()
	if err != nil {
		t.Fatal(err)
	}
	end()
	cmd := exec.Command("/bin/sleep", "600")
	cmd.SysProcAttr = Join(group)
	if cmd.Start() == nil {
		cmd.Process.Kill()
		t.Error("started in the group of a guard that is gone")
	}
}
