package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/Omniatek-fr/omnitalon/internal/instance"
)

// Every name here is invented.

// The whole command, with an engine that says private things.
func TestDiagIsMasked(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the false engine is a shell script")
	}
	home := filepath.Join(t.TempDir(), "lormont")
	t.Setenv("HOME", home)
	t.Setenv("XDG_DATA_HOME", "")
	t.Setenv("USER", "lormont")
	t.Setenv("HF_TOKEN", "invented-token")
	t.Setenv("INVENTED_API_KEY", "invented-key")
	dir, err := instance.DataDir()
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(dir, "omnitalon-engine", "vulkan", "llama-server")
	if err := os.MkdirAll(filepath.Dir(bin), 0o755); err != nil {
		t.Fatal(err)
	}
	script := "#!/bin/sh\necho \"loaded $0 for lormont on $(uname -n), $HF_TOKEN $INVENTED_API_KEY\"\necho 'Available devices:'\necho '  Vulkan0: Invented Card (8192 MiB, 7000 MiB free)'\nexit 3\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "diag.txt")
	if code := runDiag([]string{"--out", out}); code != 0 {
		t.Fatalf("code %d", code)
	}
	b, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	text := string(b)
	for _, want := range []string{"Vulkan0: Invented Card (8192 MiB, 7000 MiB free)", "exit status 3 (code 0x3)", "loaded <data>/", `"ram_total_mib"`} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in\n%s", want, text)
		}
	}
	host, _ := os.Hostname()
	for _, private := range []string{"lormont", host, home, "invented-token", "invented-key"} {
		if private != "" && strings.Contains(strings.ToLower(text), strings.ToLower(private)) {
			t.Errorf("%q is in\n%s", private, text)
		}
	}
}
