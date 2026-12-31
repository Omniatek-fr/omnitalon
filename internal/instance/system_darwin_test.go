package instance

import (
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestDataDir(t *testing.T) {
	t.Setenv("HOME", "/Users/someone")
	t.Setenv("XDG_DATA_HOME", "/data")
	if dir, err := DataDir(); err != nil || dir != "/Users/someone/Library/Application Support/Omnitalon" {
		t.Errorf("%q %v", dir, err)
	}
}

func TestKeepAwake(t *testing.T) {
	held := func() bool {
		out, err := exec.Command("/usr/bin/pmset", "-g", "assertions").CombinedOutput()
		if err != nil {
			t.Fatalf("%v: %s", err, out)
		}
		return strings.Contains(string(out), "caffeinate")
	}
	if held() {
		t.Skip("something else keeps this Mac awake")
	}
	release, err := KeepAwake()
	if err != nil {
		t.Fatal(err)
	}
	if !held() {
		t.Error("the Mac may sleep")
	}
	release()
	release()
	for range 20 {
		if !held() {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if held() {
		t.Error("the Mac is still kept awake")
	}
	caffeinate = "/usr/bin/false"
	defer func() { caffeinate = "/usr/bin/caffeinate" }()
	if _, err := KeepAwake(); err == nil {
		t.Error("the caller has to know that the Mac may sleep")
	}
}
