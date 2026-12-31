//go:build !windows

package llamacpp

import (
	"bufio"
	"context"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// Helper process: starts the fake server as Omnitalon would, prints its address, then waits to be killed.
func TestHelperProgram(t *testing.T) {
	if os.Getenv("OMNITALON_HELPER") != "1" {
		t.Skip("processus auxiliaire")
	}
	j := job()
	j.Engine.ServerPath, j.Model.Path = os.Getenv("OMNITALON_FAKE"), os.Getenv("OMNITALON_MODEL")
	j.Settings.ExtraArgs = []string{"--mode", "ok"}
	s, err := Start(context.Background(), j, os.Getenv("OMNITALON_LOG"))
	if err != nil {
		fmt.Println("ERREUR", err)
		return
	}
	fmt.Println("URL", s.BaseURL)
	time.Sleep(time.Hour)
}

func TestServerDiesWhenProgramIsKilled(t *testing.T) {
	j := withModel(t, job())
	cmd := exec.Command(os.Args[0], "-test.run", "TestHelperProgram", "-test.v")
	cmd.Env = append(os.Environ(), "OMNITALON_HELPER=1", "OMNITALON_FAKE="+buildFake(t), "OMNITALON_MODEL="+j.Model.Path,
		"OMNITALON_LOG="+filepath.Join(t.TempDir(), "srv.log"))
	out, _ := cmd.StdoutPipe()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	url := ""
	sc := bufio.NewScanner(out)
	for sc.Scan() {
		if f := strings.Fields(sc.Text()); len(f) == 2 && f[0] == "URL" {
			url = f[1]
			break
		}
	}
	if url == "" {
		t.Fatal("the helper process did not start the server")
	}
	if r, err := http.Get(url + "/health"); err != nil || r.StatusCode != 200 {
		t.Fatalf("server unreachable before the stop: %v", err)
	}
	cmd.Process.Signal(syscall.SIGKILL)
	cmd.Wait()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := http.Get(url + "/health"); err != nil {
			return // le serveur est mort avec le programme
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("the server still answers after the program was killed")
}
