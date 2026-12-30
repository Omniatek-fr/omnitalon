package launch

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/Omniatek-fr/omnitalon/internal/measure"
)

// Words that break careless quoting: spaces, accents, apostrophes, percent and dollar signs, and the rest.
var awkward = []string{
	`/home/test/My Models/été 'x' 100% $HOME $(id) ` + "`id`" + ` !x *.gguf ~/a;b&c|d<e>f.gguf`,
	"simple.gguf",
	"",
	`it's`,
	`two  spaces`,
}

func TestBashLineGivesTheProgramEveryWordAsItIs(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("bash")
	}
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("no bash")
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "bin dir é", "llama's server")
	if err := os.MkdirAll(filepath.Dir(bin), 0o755); err != nil {
		t.Fatal(err)
	}
	stub := "#!/bin/sh\nprintf '%s\\n' \"$CUDA_DEVICE_ORDER\" \"$LD_LIBRARY_PATH\"\nfor a in \"$@\"; do printf '[%s]\\n' \"$a\"; done\n"
	if err := os.WriteFile(bin, []byte(stub), 0o755); err != nil {
		t.Fatal(err)
	}
	s := Spec{Bin: bin, Args: awkward, Env: []string{"CUDA_DEVICE_ORDER=PCI_BUS_ID", "LD_LIBRARY_PATH=/a b/c'd:$X"}}
	line, err := Command(Bash, s)
	if err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("bash", "-c", line).Output()
	if err != nil {
		t.Fatalf("%v\n%s", err, line)
	}
	want := "PCI_BUS_ID\n/a b/c'd:$X\n"
	for _, a := range awkward {
		want += "[" + a + "]\n"
	}
	if string(out) != want {
		t.Fatalf("got\n%s\nwant\n%s\nline: %s", out, want, line)
	}
}

func TestPowerShellAndCmdGoldens(t *testing.T) {
	s := Spec{Bin: `C:\Users\Zoé O'Neil\AppData\Local\omnitalon\llama-server.exe`,
		Args: []string{"-m", `D:\Modèles\100% $x\a b.gguf`, "--port", "21110", "--temp", "0.7", "--alias", "it's"},
		Env:  []string{"CUDA_DEVICE_ORDER=PCI_BUS_ID"}}
	ps, err := Command(PowerShell, s)
	if err != nil {
		t.Fatal(err)
	}
	wantPS := `$env:CUDA_DEVICE_ORDER='PCI_BUS_ID'; & 'C:\Users\Zoé O''Neil\AppData\Local\omnitalon\llama-server.exe' -m 'D:\Modèles\100% $x\a b.gguf' --port 21110 --temp 0.7 --alias 'it''s'`
	if ps != wantPS {
		t.Fatalf("powershell:\n%s\nwant\n%s", ps, wantPS)
	}
	cmd, err := Command(Cmd, s)
	if err != nil {
		t.Fatal(err)
	}
	wantCmd := `set "CUDA_DEVICE_ORDER=PCI_BUS_ID" && "C:\Users\Zoé O'Neil\AppData\Local\omnitalon\llama-server.exe" -m "D:\Modèles\100% $x\a b.gguf" --port 21110 --temp 0.7 --alias "it's"`
	if cmd != wantCmd {
		t.Fatalf("cmd:\n%s\nwant\n%s", cmd, wantCmd)
	}
}

func TestPowerShellReadsTypographicQuotesAsQuotes(t *testing.T) {
	line, err := Command(PowerShell, Spec{Bin: `C:\a\p.exe`, Args: []string{"d\u2019\u00e9 x"}})
	if err != nil {
		t.Fatal(err)
	}
	if want := "& 'C:\\a\\p.exe' 'd\u2019\u2019\u00e9 x'"; line != want {
		t.Fatalf("%q want %q", line, want)
	}
}

func TestCmdTrailingBackslashAndPercentOfADefinedVariable(t *testing.T) {
	line, err := Command(Cmd, Spec{Bin: `C:\p q\x.exe`, Args: []string{`D:\dir with space\`}})
	if err != nil || !strings.HasSuffix(line, `"D:\dir with space\\"`) {
		t.Fatalf("%q %v", line, err)
	}
	lookup = func(n string) (string, bool) { return "x", n == "TEMP" }
	defer func() { lookup = os.LookupEnv }()
	if _, err := Command(Cmd, Spec{Bin: `C:\x.exe`, Args: []string{`D:\%TEMP%\m.gguf`}}); err == nil {
		t.Fatal("a defined variable between percent signs would be replaced by the shell")
	}
	if _, err := Command(Cmd, Spec{Bin: `C:\x.exe`, Args: []string{`D:\%NOPE%\m.gguf`}}); err != nil {
		t.Fatal(err)
	}
	// cmd restarts after an unmatched percent sign, and cuts the name at a colon.
	for _, w := range []string{`a% b %TEMP%`, `%TEMP:~0,3%`, `100%%TEMP%`} {
		if _, err := Command(Cmd, Spec{Bin: `C:\x.exe`, Args: []string{w}}); err == nil {
			t.Errorf("%q accepted", w)
		}
	}
	if _, err := Command(Cmd, Spec{Bin: `C:\x.exe`, Args: []string{`50% of 100%`}}); err != nil {
		t.Fatal(err)
	}
}

func TestWordsThatCannotBeWrittenAreRefused(t *testing.T) {
	for _, sh := range []string{PowerShell, Cmd} {
		if _, err := Command(sh, Spec{Bin: "x.exe", Args: []string{`a"b`}}); err == nil {
			t.Fatalf("%s: double quote accepted", sh)
		}
	}
	for _, sh := range []string{PowerShell, Cmd, Bash} {
		if _, err := Command(sh, Spec{Bin: "x", Args: []string{"a\nb"}}); err == nil {
			t.Fatalf("%s: newline accepted", sh)
		}
	}
	if _, err := Command("fish", Spec{Bin: "x"}); err == nil {
		t.Fatal("unknown shell accepted")
	}
}

func TestNewSpecKeepsEverythingMeasured(t *testing.T) {
	measured := []string{"/opt/e/llama-server", "-m", "/m/a.gguf", "--port", "21250", "--host", "127.0.0.1", "-c", "16384", "-np", "1",
		"--jinja", "--metrics", "-fa", "on", "--cache-ram", "0", "--fit", "on", "-lv", "4", "--reasoning", "off",
		"--temp", "0.7", "-ub", "1024", "--alias", "omnitalon-0123", "-ctk", "q8_0"}
	s, err := NewSpec(Target{Model: "qwen/q4", Measured: measured, Config: measure.Config{Files: []string{"/m/a.gguf"}}}, 21112, "windows")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"-m", "/m/a.gguf", "--host", "127.0.0.1", "-c", "16384", "-np", "1", "--jinja", "-fa", "on", "--cache-ram", "0",
		"--fit", "on", "--reasoning", "off", "--temp", "0.7", "-ub", "1024", "-ctk", "q8_0",
		"--cors-origins", "localhost", "--port", "21112", "--alias", "qwen-q4"}
	if !slices.Equal(s.Args, want) || s.Bin != "/opt/e/llama-server" || s.Port != 21112 {
		t.Fatalf("args = %v", s.Args)
	}
	if !slices.Equal(s.Env, []string{"CUDA_DEVICE_ORDER=PCI_BUS_ID"}) {
		t.Fatalf("env = %v", s.Env)
	}
	// The model comes from the files of the answer, even when the measured line names another path.
	s3, _ := NewSpec(Target{Model: "m", Measured: measured, Config: measure.Config{Files: []string{"/n/b.gguf"}}}, 21110, "windows")
	if i := slices.Index(s3.Args, "-m"); i < 0 || s3.Args[i+1] != "/n/b.gguf" {
		t.Fatalf("%v", s3.Args)
	}
	// An alias is one name: a comma would make two.
	if s4, _ := NewSpec(Target{Model: "user/a,b c", Measured: measured}, 21110, "windows"); !slices.Contains(s4.Args, "user-a-b-c") {
		t.Fatalf("%v", s4.Args)
	}
	// A guard already measured is not asked twice, and a missing line is ours to report.
	m2 := append(slices.Clone(measured), "--cors-origins", "localhost")
	s2, _ := NewSpec(Target{Model: "m", Measured: m2}, 21110, "windows")
	if n := strings.Count(strings.Join(s2.Args, " "), "--cors-origins"); n != 1 {
		t.Fatalf("%d guards", n)
	}
	if _, err := NewSpec(Target{Model: "m"}, 21110, "linux"); err == nil {
		t.Fatal("no measured command")
	}
}
