package launch

import (
	"os"
	"testing"

	"github.com/Omniatek-fr/omnitalon/internal/guard"
	"github.com/Omniatek-fr/omnitalon/internal/measure"
)

// TestMain also plays the guard of the engines, on macOS.
func TestMain(m *testing.M) {
	if len(os.Args) == 2 && os.Args[1] == guard.Command {
		os.Exit(guard.Main())
	}
	os.Exit(m.Run())
}

func measureConfig(t *testing.T, file string) measure.Config {
	return measure.Config{ModelID: "m", Files: []string{file}}
}

func killPID(t *testing.T, pid int) {
	p, err := os.FindProcess(pid)
	if err != nil {
		t.Fatal(err)
	}
	p.Kill()
}
