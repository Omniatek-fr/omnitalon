package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"os/signal"
	"os/user"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Omniatek-fr/omnitalon/internal/engine/llamacpp"
	"github.com/Omniatek-fr/omnitalon/internal/hardware"
	"github.com/Omniatek-fr/omnitalon/internal/instance"
)

// runDiag writes what the program can read of the cards, for a user to send back. The names of the user and of the PC, the
// personal folder, serial numbers and the names of the user's programs are masked.
func runDiag(args []string) int {
	flags := flag.NewFlagSet("diag", flag.ContinueOnError)
	out := flags.String("out", "", say("fichier à écrire ; sans lui, le texte s'affiche", "file to write; without it, the text is shown"))
	if err := flags.Parse(args); err != nil || flags.NArg() > 0 {
		fmt.Fprintln(os.Stderr, "usage: omnitalon diag [--out FILE]")
		return 2
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	dir, err := instance.DataDir()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	text := thisPC().mask(diagText(ctx, dir))
	if *out == "" {
		fmt.Print(text)
		return 0
	}
	if err := os.WriteFile(*out, []byte(text), 0o600); err != nil {
		fmt.Fprintln(os.Stderr, say("écriture du diagnostic :", "writing the report:"), err)
		return 1
	}
	fmt.Println(say("Diagnostic écrit :", "Report written:"), *out)
	return 0
}

// diagText is the report before the masking.
func diagText(ctx context.Context, data string) string {
	var b strings.Builder
	section := func(source, text string, err error) {
		fmt.Fprintf(&b, "\n== %s\n", source)
		if err != nil {
			fmt.Fprintf(&b, "error: %s\n", errorText(err))
		}
		if text = strings.TrimSpace(text); text != "" {
			fmt.Fprintln(&b, text)
		}
	}
	fmt.Fprintf(&b, "omnitalon diag\nversion %s, %s/%s\n", version, runtime.GOOS, runtime.GOARCH)
	m := hardware.Diagnose(ctx, data, section)
	machine, warnings := understood(m)
	section("what the program understood", machine, nil)
	section("warnings", warnings, nil)
	engines := findEngines(data)
	if len(engines) == 0 {
		section("llama.cpp --list-devices", "no engine installed", nil)
	}
	for _, bin := range engines {
		text, err := listDevices(ctx, bin)
		section("llama.cpp --list-devices: "+bin, text, err)
	}
	return b.String()
}

// understood writes m and what Busy says of it, without the names of the user's programs.
func understood(m hardware.Machine) (machine, warnings string) {
	busy := hardware.Busy(m)
	m.Programs = slices.Clone(m.Programs)
	for i := range m.Programs {
		m.Programs[i].Name = hardware.PublicName(m.Programs[i].Name)
	}
	for _, f := range busy {
		if names, ok := f.Params["programs"].([]string); ok {
			for i := range names {
				names[i] = hardware.PublicName(names[i])
			}
		}
	}
	return asJSON(m), asJSON(busy)
}

func asJSON(v any) string {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err.Error()
	}
	return string(b)
}

// errorText adds the number of a system error: Windows writes its sentences in the language of the user.
func errorText(err error) string {
	if e, ok := errors.AsType[syscall.Errno](err); ok {
		return fmt.Sprintf("%v (code %d)", err, uint32(e))
	}
	if e, ok := errors.AsType[*exec.ExitError](err); ok {
		return fmt.Sprintf("%v (code 0x%X)", err, uint32(e.ExitCode()))
	}
	return err.Error()
}

// findEngines looks for the llama.cpp builds installed under dir, one per variant.
func findEngines(dir string) []string {
	name := "llama-server"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	var out []string
	filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() && d.Name() == name {
			out = append(out, path)
		}
		return nil // a folder that cannot be read hides only its own content
	})
	return out
}

func listDevices(ctx context.Context, bin string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute) // an antivirus reads a new engine before its first start
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "--list-devices")
	cmd.Env = llamacpp.ServerEnv(bin)
	cmd.WaitDelay = 5 * time.Second
	hardware.NoWindow(cmd)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// identity is what must not leave the PC.
type identity struct {
	homes, users, hosts []string
}

func thisPC() identity {
	var id identity
	home, _ := os.UserHomeDir()
	id.homes = []string{home, os.Getenv("USERPROFILE"), os.Getenv("HOME")}
	id.users = []string{os.Getenv("USER"), os.Getenv("USERNAME"), os.Getenv("LOGNAME"), filepath.Base(home)}
	if u, err := user.Current(); err == nil {
		domain, name, found := strings.Cut(u.Username, `\`)
		if !found {
			domain, name = "", u.Username
		}
		id.homes = append(id.homes, u.HomeDir)
		id.hosts = append(id.hosts, domain)
		id.users = append(append(id.users, name, u.Name), strings.Fields(u.Name)...)
	}
	host, _ := os.Hostname()
	short, _, _ := strings.Cut(host, ".")
	id.hosts = append(id.hosts, host, short, os.Getenv("COMPUTERNAME"), os.Getenv("USERDOMAIN"))
	return id
}

var (
	anyHome = regexp.MustCompile(`(?i)([\\/](?:users|home)[\\/]+)[^\\/\r\n"<>|:*?]+`) // also another account, and "C:\Users\JOHNSM~1"
	serials = []*regexp.Regexp{
		regexp.MustCompile(`(?i)\b(?:GPU-|MIG-)?[0-9a-f]{8}-(?:[0-9a-f]{4}-){3}[0-9a-f]{12}\b`), // cards, disks, Windows
		regexp.MustCompile(`(?i)\b(?:[0-9a-f]{2}[:-]){5}[0-9a-f]{2}\b`),                         // network cards
		regexp.MustCompile(`(?i)\bS-1-5-21(?:-\d+)+\b`),                                         // Windows accounts
	}
	serialLine = regexp.MustCompile(`(?i)((?:serial(?:[ _-]?(?:number|num|no))?\b|\bS/N\b)[^:=\r\n]*[:=][ \t]*)\S[^\r\n]*`)
	serialWord = regexp.MustCompile(`(?i)((?:serial(?:[ _-]?(?:number|num|no))?|\bS/N)\.?[ \t]+)[\w-]*\d[\w-]*`) // without ":" or "="
)

// ordinary are names of accounts and of PCs that say nothing of a person, and that the report needs: "Windows 11", "Debian".
var ordinary = []string{"windows", "microsoft", "linux", "ubuntu", "debian", "fedora", "nvidia", "geforce", "amd", "radeon", "intel", "user"}

func isOrdinary(name string) bool { return slices.Contains(ordinary, strings.ToLower(name)) }

// mask replaces every private value, whatever its case and its slashes.
func (id identity) mask(text string) string {
	for _, home := range longest(id.homes) {
		if len(home) < 4 { // "/" or "C:\"
			continue
		}
		for _, form := range []string{home, strings.ReplaceAll(home, `\`, `\\`), filepath.ToSlash(home), strings.ReplaceAll(home, `\`, "/")} {
			text = replaceWord(text, form, "<home>", false)
		}
	}
	text = anyHome.ReplaceAllString(text, "${1}<user>")
	text = serialLine.ReplaceAllString(text, "${1}<serial>")
	text = serialWord.ReplaceAllString(text, "${1}<serial>")
	for _, re := range serials {
		text = re.ReplaceAllString(text, "<serial>")
	}
	for _, host := range slices.DeleteFunc(longest(id.hosts), isOrdinary) {
		text = replaceWord(text, host, "<pc>", len(host) >= 5)
	}
	for _, name := range slices.DeleteFunc(longest(id.users), isOrdinary) {
		text = replaceWord(text, name, "<user>", len(name) >= 5)
	}
	return text
}

// longest sorts the values so that a name inside another one does not leave a piece of it. An empty home gives the name ".":
// a value without a letter or a digit is dropped.
func longest(values []string) []string {
	out := slices.DeleteFunc(slices.Clone(values), func(s string) bool { return !strings.ContainsFunc(s, letter) })
	slices.SortFunc(out, func(a, b string) int { return cmp.Or(cmp.Compare(len(b), len(a)), strings.Compare(a, b)) })
	return slices.Compact(out)
}

// replaceWord replaces old, in any case. A short name is replaced only as a word of its own, unless inside is set: "al" must
// not break "total". The labels already written stay whole.
func replaceWord(text, old, label string, inside bool) string {
	var b strings.Builder
	from := 0
	for _, at := range regexp.MustCompile(`<(?:home|user|pc|serial)>|(?i:`+regexp.QuoteMeta(old)+`)`).FindAllStringIndex(text, -1) {
		if text[at[0]] == '<' {
			continue
		}
		before, _ := utf8.DecodeLastRuneInString(text[:at[0]])
		after, _ := utf8.DecodeRuneInString(text[at[1]:])
		if !inside && (letter(before) || letter(after)) {
			continue
		}
		b.WriteString(text[from:at[0]] + label)
		from = at[1]
	}
	return b.String() + text[from:]
}

func letter(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }
