// Package share writes the texts a user may send to the project: the card of a result and the report of a problem.
// Every text is masked before it is shown, so what is shown is what is sent.
package share

import (
	"os"
	"os/user"
	"regexp"
	"slices"
	"strings"
)

// Masker removes what identifies the user or the PC. The zero value masks only by pattern.
type Masker struct {
	User  string
	Name  string // full name of the user, as the system knows it
	Host  string
	Home  string
	Paths []string // folders and files of models: the most private paths, hidden as <models>
}

// Here reads the user, the PC and the home folder of this program.
func Here(paths ...string) Masker {
	m := Masker{Paths: paths}
	m.Home, _ = os.UserHomeDir()
	m.Host, _ = os.Hostname()
	if u, err := user.Current(); err == nil {
		m.User = u.Username
		m.Name, _, _ = strings.Cut(u.Name, ",")          // GECOS fields are comma separated
		if i := strings.LastIndex(m.User, `\`); i >= 0 { // DOMAIN\name
			m.User = m.User[i+1:]
		}
	}
	return m
}

var (
	// A path with spaces ends at its file extension; a folder alone ends at the first space.
	winFile = regexp.MustCompile(`\b[A-Za-z]:[\\/][^"'<>|*?\r\n]*?\.[A-Za-z0-9]{1,8}($|[\s"'<>|*?,;)\]])`)
	uncFile = regexp.MustCompile(`\\\\[^"'<>|*?\r\n]*?\.[A-Za-z0-9]{1,8}($|[\s"'<>|*?,;)\]])`)
	winPath = regexp.MustCompile(`\b[A-Za-z]:[\\/][^\s"'<>|*?]*`)
	uncPath = regexp.MustCompile(`\\\\[^\s"'<>|*?]+`)
	// A Unix path with spaces is found only by the extensions of the files that the program names: any other word with a dot
	// further on the line would be taken with it.
	unixFile = regexp.MustCompile(`(^|[\s"'=(\[,;])/[A-Za-z0-9_.~-][^"'<>|*?\r\n]*?\.(?:gguf|part|jinja|json|log|txt|so|exe|bin|py|db)($|[\s"'<>|*?,;:)\]])`)
	unixPath = regexp.MustCompile(`(^|[\s"'=(\[,;])/[A-Za-z0-9_.~-][^\s"'<>|*?]*`)
	tilde    = regexp.MustCompile(`(^|[\s"'=(\[,;])~/[^\s"'<>|*?]*`)
	labelled = regexp.MustCompile(`(?i)\b(serial(?: ?number)?|s/n)(\s*[:=]\s*)[^\r\n,;]+|\b(uuid|guid)(\s*[:=]\s*)\S+`)
	gpuUUID  = regexp.MustCompile(`\bGPU-[0-9a-fA-F-]{8,}`)
	uuid     = regexp.MustCompile(`\b[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}\b`)
	mac      = regexp.MustCompile(`\b(?:[0-9a-fA-F]{2}[:-]){5}[0-9a-fA-F]{2}\b`)
	longHex  = regexp.MustCompile(`\b[0-9a-fA-F]{16,}\b`)
)

// Mask replaces, in this order: the model paths, the home folder, any other path (a Windows path with spaces up to
// its extension, any absolute Unix path, ~/), the full name, the user and PC names (as whole words), and serial numbers. Paths go first because they hold the names.
func (m Masker) Mask(s string) string {
	paths := slices.Clone(m.Paths)
	slices.SortFunc(paths, func(a, b string) int { return len(b) - len(a) })
	for _, p := range paths {
		s = replaceFold(s, p, "<models>")
		s = replaceFold(s, strings.ReplaceAll(p, `\`, "/"), "<models>")
	}
	s = replaceFold(s, m.Home, "<home>")
	s = replaceFold(s, strings.ReplaceAll(m.Home, `\`, "/"), "<home>")
	for _, re := range []*regexp.Regexp{winFile, uncFile} {
		s = re.ReplaceAllString(s, "<path>${1}")
	}
	s = unixFile.ReplaceAllString(s, "${1}<path>${2}")
	for _, re := range []*regexp.Regexp{winPath, uncPath} {
		s = re.ReplaceAllString(s, "<path>")
	}
	for _, re := range []*regexp.Regexp{unixPath, tilde} {
		s = re.ReplaceAllString(s, "${1}<path>")
	}
	s = word(s, m.Name, "<user>")
	s = word(s, m.User, "<user>")
	s = word(s, m.Host, "<pc>")
	s = labelled.ReplaceAllString(s, "${1}${2}${3}${4}<serial>")
	for _, re := range []*regexp.Regexp{gpuUUID, uuid, mac, longHex} {
		s = re.ReplaceAllString(s, "<serial>")
	}
	return s
}

// replaceFold replaces every occurrence of old, whatever its case (Windows paths ignore case).
func replaceFold(s, old, new string) string {
	if old == "" {
		return s
	}
	return regexp.MustCompile(`(?i)`+regexp.QuoteMeta(old)).ReplaceAllLiteralString(s, new)
}

// word replaces a name where it stands alone. The separators are consumed, so a second pass takes names that touch.
func word(s, name, with string) string {
	if len([]rune(name)) < 2 {
		return s
	}
	re := regexp.MustCompile(`(?i)(^|[^\p{L}\p{N}_])` + regexp.QuoteMeta(name) + `($|[^\p{L}\p{N}_])`)
	for range 2 {
		s = re.ReplaceAllString(s, "${1}"+with+"${2}")
	}
	return s
}
