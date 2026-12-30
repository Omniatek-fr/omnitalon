package launch

import (
	"os"
	"testing"

	"github.com/Omniatek-fr/omnitalon/internal/measure"
)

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
