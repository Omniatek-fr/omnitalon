// Package share writes the texts a user may send to the project: the card of a result and the report of a problem. It holds the
// one masking of the program. Every text is masked before it is shown, so what is shown is what is sent.
package share

import (
	"cmp"
	"context"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Masker removes what identifies the user or the PC. The zero value masks only by pattern.
type Masker struct {
	Homes  []string
	Users  []string // names of the account and of its owner
	Hosts  []string
	Models []string // folders and files of models, hidden as <models>
	Data   string   // folder of the program, hidden as <data>
}

// Here reads the names of the user and of the PC, and the home folder.
func Here(models ...string) Masker {
	m := Masker{Models: models}
	home, _ := os.UserHomeDir()
	m.Homes = []string{home, os.Getenv("USERPROFILE"), os.Getenv("HOME")}
	m.Users = []string{os.Getenv("USER"), os.Getenv("USERNAME"), os.Getenv("LOGNAME"), filepath.Base(home)}
	if u, err := user.Current(); err == nil {
		domain, name, found := strings.Cut(u.Username, `\`)
		if !found {
			domain, name = "", u.Username
		}
		full, _, _ := strings.Cut(u.Name, ",") // the other fields are an office and telephones
		m.Homes = append(m.Homes, u.HomeDir)
		m.Hosts = append(m.Hosts, domain)
		m.Users = append(append(m.Users, name, full), firstAndLast(full)...)
	}
	host, _ := os.Hostname()
	short, _, _ := strings.Cut(host, ".")
	m.Hosts = append(m.Hosts, host, short, os.Getenv("COMPUTERNAME"), os.Getenv("USERDOMAIN"))
	if runtime.GOOS == "darwin" { // "Jean’s MacBook Pro", and the name it gives to the network
		for _, key := range []string{"ComputerName", "LocalHostName"} {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			out, _ := exec.CommandContext(ctx, "/usr/sbin/scutil", "--get", key).Output()
			cancel()
			m.Hosts = append(m.Hosts, strings.TrimSpace(string(out)))
		}
	}
	return m
}

// firstAndLast gives the words of a full name, without those that every text holds.
func firstAndLast(full string) []string {
	return slices.DeleteFunc(strings.Fields(full), func(w string) bool {
		return utf8.RuneCountInString(w) < 3 || slices.Contains([]string{"des", "les", "van", "von", "der", "den", "del"}, strings.ToLower(w))
	})
}

// ordinary are names of accounts and of PCs that say nothing of a person, and that a report needs: "Windows 11", "Debian".
var ordinary = []string{"windows", "microsoft", "linux", "ubuntu", "debian", "fedora", "nvidia", "geforce", "amd", "radeon", "intel", "user", "localhost",
	"apple", "mac", "macos", "darwin", "metal", "macbook", "macbook pro", "macbook air", "imac", "mac mini", "mac studio", "mac pro"}

func isOrdinary(name string) bool {
	return slices.Contains(ordinary, strings.ToLower(strings.ReplaceAll(name, "-", " ")))
}

var (
	secrets = []struct {
		re   *regexp.Regexp
		with string
	}{
		{regexp.MustCompile(`\b(?:hf|gh[pousr]|github_pat)_\w{10,}|\bsk-[\w-]{16,}`), "<secret>"},
		{regexp.MustCompile(`([#?&](?:t|token)=)[^\s&"'<]+`), "${1}<secret>"}, // the local address
		{regexp.MustCompile(`\b[A-Z2-7]{26}\b`), "<secret>"},                  // the same alone: rand.Text
		{regexp.MustCompile(`(?i)("?\b(?:token|password|secret|api[_-]?key)"\s*:\s*")[^"]+`), "${1}<secret>"},
		{regexp.MustCompile(`(?i)\b((?:password|secret|api[_-]?key)\s*=\s*)[^\s"'<]+`), "${1}<secret>"},
		{regexp.MustCompile(`(?i)\b(bearer\s+)[^\s"'<]+`), "${1}<secret>"},
		{regexp.MustCompile(`(://)[^/\s@"'<]+@`), "${1}<secret>@"},              // of a proxy
		{regexp.MustCompile(`(https?://[^\s"'?<]+\?)[^\s"'<]+`), "${1}<query>"}, // a signed download
		{regexp.MustCompile(`[\p{L}\p{N}._%+-]+@[\p{L}\p{N}-]+(?:\.[\p{L}\p{N}-]+)*\.\p{L}{2,}\b`), "<email>"},
		{regexp.MustCompile(`\b(?:192\.168|172\.(?:1[6-9]|2\d|3[01])|10\.` + octet + `)(?:\.` + octet + `){2}\b`), "<ip>"},
		{regexp.MustCompile(`\[[0-9a-fA-F:]{6,}(?:%\w+)?\](:\d)`), "<ip>${1}"},
	}

	anyHome = regexp.MustCompile(`(?i)([\\/](?:users|home)[\\/]+)[^\\/\r\n"<>|:*?]+`) // also another account, and "C:\Users\JOHNSM~1"
	volume  = regexp.MustCompile(`/Volumes/[^\r\n"<>:]+`)                             // the name of a disk may hold spaces
	// A path with spaces ends at its quote, at the ":" of a system error or at its file extension; a folder alone ends at the first
	// space. A Unix one is found only by the extensions of the files that the program names: any other word with a dot further on
	// the line would be taken with it.
	paths = []*regexp.Regexp{
		regexp.MustCompile(`"((?:[A-Za-z]:[\\/]|\\\\|~?/)[^"<>\r\n]+)"`),
		regexp.MustCompile(`\b(?i:open|create|mkdir|rmdir|l?stat|statfs|remove|unlink|unlinkat|rename|chmod|chdir|truncate|read|write|link|symlink|readlink|exec|CreateFile|GetFileAttributesEx|FindFirstFile|DeleteFile|RemoveDirectory) ((?:[A-Za-z]:[\\/]|\\\\|/)[^"<>|*?:\r\n]*): `),
		regexp.MustCompile(`(?:^|[^\p{L}\p{N}])([A-Za-z]:[\\/][^"'<>|*?:\r\n]*?\.[A-Za-z0-9]{1,8})(?:$|[\s"'<>|*?,;:)\]])`),
		regexp.MustCompile(`(?:^|[\s"'=(\[,;])(\\\\[^"'<>|*?:\\\r\n][^"'<>|*?:\r\n]*?\.[A-Za-z0-9]{1,8})(?:$|[\s"'<>|*?,;:)\]])`),
		regexp.MustCompile(`(?:^|[\s"'=(\[,;])(/[A-Za-z0-9_.~-][^"'<>|*?:\r\n]*?\.(?:gguf|part|jinja|json|log|txt|so|dylib|exe|bin|py|db))(?:$|[\s"'<>|*?,;:)\]])`),
		regexp.MustCompile(`(?:^|[^\p{L}\p{N}])([A-Za-z]:[\\/][^\s"'<>|*?]*)`),
		regexp.MustCompile(`(?:^|[\s"'=(\[,;])(\\\\[^\s"'<>|*?\\][^\s"'<>|*?]*)`),
		regexp.MustCompile(`(?:^|[\s"'=(\[,;])(/[\p{L}\p{N}_.~-][^\s"'<>|*?:,;)\]]*)`),
		regexp.MustCompile(`(?:^|[\s"'=(\[,;])(~/[^\s"'<>|*?]*)`),
	}
	// systemPath are the folders that every PC has, the routes of the local servers, and Users, whose names are already hidden. "D:\a\llama.cpp" is where llama.cpp was compiled: a crash names
	// a source file there.
	systemPath = regexp.MustCompile(`^(?i:[a-z]:[\\/]+(?:windows|program|program files(?: \(x86\))?|programdata|users|a[\\/]llama\.cpp)(?:[\\/\s]|$))` +
		`|^/(?:usr|lib|lib64|opt|sys|proc|dev|etc|bin|sbin|tmp|private/tmp|private/etc|System|Library|home|Users|Applications/Omnitalon\.app|api|v1|health|props|completion)(?:/|$)`)

	serialLine = regexp.MustCompile(`(?i)((?:serial(?:[ _-]?(?:number|num|no))?\b|\bS/N\b)[^:=\r\n]*[:=][ \t]*)\S[^\r\n]*`)
	serialWord = regexp.MustCompile(`(?i)((?:serial(?:[ _-]?(?:number|num|no))?|\bS/N)\.?[ \t]+)[\w-]*\d[\w-]*`) // without ":" or "="
	serials    = []*regexp.Regexp{
		regexp.MustCompile(`(?i)\b(?:GPU-|MIG-)?[0-9a-f]{8}-(?:[0-9a-f]{4}-){3}[0-9a-f]{12}\b`), // cards, disks, Windows, Mac
		regexp.MustCompile(`(?i)\b[0-9a-f]{8}-[0-9a-f]{16}\b`),                                  // Mac with an Apple chip
		regexp.MustCompile(`(?i)\b(?:[0-9a-f]{2}[:-]){5}[0-9a-f]{2}\b`),                         // network cards
		regexp.MustCompile(`(?i)\bS-1-5-21(?:-\d+)+\b`),                                         // Windows accounts
	}
	longHex  = regexp.MustCompile(`(?i)\.?\b[0-9a-f]{16,}\b`)
	serialID = regexp.MustCompile(`(?i)((?:uu|gu|ud)id"?[ \t]*[:=][ \t]*"?)[0-9a-f{-][0-9a-f{}-]{7,}`)

	// hosts are the names that a system gives to a PC by itself: "Jeans-MacBook-Pro.local", "MacBook-Pro-de-Jean", "DESKTOP-1A2B3C4".
	hosts = []*regexp.Regexp{
		regexp.MustCompile(`(?i)[\p{L}\p{N}][\p{L}\p{N}’'-]*\.(?:local|lan|localdomain)\b`),
		regexp.MustCompile(`(?i)[\p{L}\p{N}][\p{L}\p{N}’'-]*-(?:macbook|imac|mac-mini|mac-studio|mac-pro)(?:-[\p{L}\p{N}-]+)?\b`),
		regexp.MustCompile(`(?i)\b(?:macbook(?:-pro|-air)?|imac|mac-mini|mac-studio|mac-pro)-(?:de|d|von|van|di|of)-[\p{L}\p{N}-]+`),
		regexp.MustCompile(`\b(?:DESKTOP|LAPTOP|WIN)-[A-Z0-9]{6,}\b`),
	}
)

const octet = `(?:25[0-5]|2[0-4]\d|1?\d?\d)`

// Mask replaces every private value, whatever its case and its slashes. Paths go first because they hold the names.
func (m Masker) Mask(text string) string {
	for _, s := range secrets {
		text = s.re.ReplaceAllString(text, s.with)
	}
	for _, p := range m.folders() {
		for _, form := range []string{p.path, strings.ReplaceAll(p.path, `\`, `\\`), strings.ReplaceAll(p.path, `\`, "/")} {
			text = replaceWord(text, form, p.label, false)
		}
	}
	text = anyHome.ReplaceAllString(text, "${1}<user>")
	text = volume.ReplaceAllString(text, "<path>")
	for _, re := range paths {
		text = maskPaths(text, re)
	}
	text = serialLine.ReplaceAllString(text, "${1}<serial>")
	text = serialWord.ReplaceAllString(text, "${1}<serial>")
	text = serialID.ReplaceAllString(text, "${1}<serial>")
	for _, re := range serials {
		text = re.ReplaceAllString(text, "<serial>")
	}
	text = longHex.ReplaceAllStringFunc(text, func(s string) string {
		if s[0] == '.' || !strings.ContainsAny(s, "abcdefABCDEF") { // a measure: 0.8333333333333334
			return s
		}
		return "<serial>"
	})
	for _, host := range slices.DeleteFunc(longest(m.Hosts), isOrdinary) {
		text = replaceWord(text, host, "<pc>", utf8.RuneCountInString(host) >= 5)
	}
	for _, re := range hosts {
		text = re.ReplaceAllString(text, "<pc>")
	}
	for _, name := range slices.DeleteFunc(longest(m.Users), isOrdinary) {
		text = replaceWord(text, name, "<user>", utf8.RuneCountInString(name) >= 5)
	}
	return text
}

type folder struct{ path, label string }

// folders are the known ones, the longest first: one may be inside another. The folder of the models may not exist yet: the
// ones above it are then read, and are as private.
func (m Masker) folders() []folder {
	var out []folder
	add := func(label string, list ...string) {
		for _, p := range list {
			if p = strings.TrimRight(p, `\/`); len(p) >= 4 && strings.ContainsFunc(p, letter) { // not "/" nor "C:\"
				out = append(out, folder{p, label})
			}
		}
	}
	add("<home>", m.Homes...)
	add("<data>", m.Data)
	add("<models>", m.Models...)
	for _, p := range m.Models {
		for at := strings.LastIndexAny(p, `\/`); at > 0; at = strings.LastIndexAny(p, `\/`) {
			if p = p[:at]; strings.Contains(p, " ") && !systemPath.MatchString(p) { // the others are found by their form
				add("<path>", p)
			}
		}
	}
	slices.SortStableFunc(out, func(a, b folder) int { return cmp.Compare(len(b.path), len(a.path)) })
	return out
}

// maskPaths replaces the first group of re, except the folders that every PC has. What follows on the line is read again.
func maskPaths(text string, re *regexp.Regexp) string {
	var b strings.Builder
	for {
		at := re.FindStringSubmatchIndex(text)
		if at == nil {
			return b.String() + text
		}
		from, to := at[2], at[3]
		b.WriteString(text[:from])
		if systemPath.MatchString(text[from:to]) {
			if space := strings.IndexAny(text[from:to], " \t"); space >= 0 {
				to = from + space
			}
			b.WriteString(text[from:to])
		} else {
			b.WriteString("<path>")
		}
		text = text[to:]
	}
}

// longest sorts the values so that a name inside another one does not leave a piece of it. An empty home gives the name ".": a
// value without a letter or a digit is dropped, and one of a single letter too.
func longest(values []string) []string {
	out := slices.DeleteFunc(slices.Clone(values), func(s string) bool { return utf8.RuneCountInString(s) < 2 || !strings.ContainsFunc(s, letter) })
	slices.SortFunc(out, func(a, b string) int { return cmp.Or(cmp.Compare(len(b), len(a)), strings.Compare(a, b)) })
	return slices.Compact(out)
}

// replaceWord replaces old, in any case. A short name is replaced only as a word of its own, unless inside is set: "al" must
// not break "total". The labels already written stay whole.
func replaceWord(text, old, label string, inside bool) string {
	var b strings.Builder
	from := 0
	for _, at := range regexp.MustCompile(`<[a-z]+>|(?i:`+regexp.QuoteMeta(old)+`)`).FindAllStringIndex(text, -1) {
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
