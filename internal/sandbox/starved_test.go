package sandbox_test

import (
	"context"
	"encoding/json"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/Omniatek-fr/omnitalon/internal/sandbox"
	"github.com/Omniatek-fr/omnitalon/internal/scoring"
)

// On a PC short of memory, one answer that the scorers cannot hold is unscored, and the others keep their scores.
func TestGreedyAnswerIsAloneOnAPCShortOfMemory(t *testing.T) {
	t.Chdir(t.TempDir()) // the child starts here
	if err := os.WriteFile(sandbox.RefuseFile, []byte(strconv.Itoa(45_000_000)), 0o600); err != nil {
		t.Fatal(err)
	}
	item := func(check, answer string) scoring.Item {
		text, _ := json.Marshal(answer)
		return scoring.Item{ID: "q", Category: "c", Task: json.RawMessage(`{"id":"q","prompt":"?","check":` + check + `}`), Answer: text}
	}
	const number = `{"type":"number","answer":1}`
	greedy := item(`{"type":"json","expect":{"a":1}}`, "```json\n["+strings.Repeat(`[{}],`, 200_000)+"0]\n```")
	right, wrong := item(number, "ANSWER: 1"), item(number, "ANSWER: 2")
	items := []scoring.Item{right, wrong, right, greedy, right, wrong, right}

	box := sandbox.Open(sandbox.Config{CacheDir: sandbox.SharedCache()})
	defer box.Close()
	verdicts, err := scoring.Score(context.Background(), box, items)
	if err != nil {
		t.Fatal(err)
	}
	for i, v := range verdicts {
		want := sandbox.Passed
		switch i {
		case 1, 5:
			want = sandbox.Failed
		case 3:
			want = sandbox.Unscored
		}
		if v.State != want || v.Detail == "" {
			t.Errorf("answer %d: %s, want %s: %.300s", i, v.State, want, v.Detail)
		}
	}
	if lo, hi, err := scoring.Interval(context.Background(), box, verdicts, map[string]string{"q": "c"}); err != nil || lo > hi {
		t.Errorf("interval %v %v: %v", lo, hi, err)
	}
}
