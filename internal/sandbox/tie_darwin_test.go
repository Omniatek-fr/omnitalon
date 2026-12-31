package sandbox

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

func TestMemoryUsed(t *testing.T) {
	before := memoryUsed()
	block, err := reserveMemory(64 << 20)
	if err != nil {
		t.Fatal(err)
	}
	defer releaseMemory(block)
	if err := commitMemory(block); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < len(block); i += 4096 {
		block[i] = 1
	}
	if grown := int64(memoryUsed() - before); before == 0 || grown < 60<<20 || grown > 128<<20 {
		t.Errorf("%d bytes, then %d more for 64 MiB", before, grown)
	}
}

// A child that goes over its limit dies, whatever allocates.
func TestTooMuchMemory(t *testing.T) {
	if os.Getenv("OMNITALON_TEST_GREEDY") != "" {
		if err := limitChild(); err != nil {
			t.Fatal(err)
		}
		var kept [][]byte
		for range 64 {
			block := make([]byte, 64<<20)
			for i := 0; i < len(block); i += 4096 {
				block[i] = 1
			}
			kept = append(kept, block)
		}
		t.Fatalf("%d blocks and still there", len(kept))
	}
	cmd := exec.Command(os.Args[0], "-test.run", "^TestTooMuchMemory$")
	cmd.Env = append(os.Environ(), "OMNITALON_TEST_GREEDY=1")
	if out, err := cmd.CombinedOutput(); err == nil || !strings.Contains(string(out), "mémoire du processus") {
		t.Errorf("%v: %s", err, out)
	}
}
