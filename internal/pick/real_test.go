//go:build windows || darwin

package pick

import (
	"context"
	"errors"
	"testing"
	"time"
)

// The real windows, closed by the program after some seconds. An error before this end means that the window did not open.
func TestRealWindow(t *testing.T) {
	if testing.Short() || !Can() {
		t.Skip("no desktop")
	}
	for _, what := range []string{Folder, Model} {
		for _, start := range []string{"", t.TempDir()} {
			const wait = 4 * time.Second
			ctx, cancel := context.WithTimeout(context.Background(), wait)
			begin, title := time.Now(), "Omnitalon test: "+what
			seen := make(chan bool, 1)
			go func() { seen <- appears(ctx, title) }()
			path, err := Open(ctx, what, start, title)
			took := time.Since(begin)
			cancel()
			if path != "" || !errors.Is(err, context.DeadlineExceeded) || took < wait || took > wait+10*time.Second {
				t.Errorf("%s from %q: %q, %v after %v", what, start, path, err, took)
			}
			if !<-seen {
				t.Errorf("%s from %q: no window", what, start)
			}
		}
	}
}
