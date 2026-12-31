package report

import (
	"bufio"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// bom tells the programs that open a text file that this one is UTF-8: some of them guess wrong without it.
const bom = "\ufeff"

// Write writes the text in the file that the user named.
func Write(path, text string) error { return os.WriteFile(path, []byte(bom+text), 0o600) }

// Save writes the text where the user finds it: Downloads, else the desktop, else the home folder. It never replaces a file.
func Save(text string) (string, error) { return saveIn(folders(), text, time.Now()) }

func saveIn(folders []string, text string, now time.Time) (string, error) {
	err := errors.New("no folder of the user is known")
	name := "omnitalon-report-" + now.Format("2006-01-02-1504")
	for _, dir := range folders {
		if !filepath.IsAbs(dir) {
			continue
		}
		for n := 1; n < 100; n++ {
			path := filepath.Join(dir, name+".txt")
			if n > 1 {
				path = filepath.Join(dir, name+"-"+strconv.Itoa(n)+".txt")
			}
			var f *os.File
			if f, err = os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600); errors.Is(err, os.ErrExist) {
				continue
			} else if err != nil {
				break // no such folder, or the system refuses it
			}
			_, err = f.WriteString(bom + text)
			if err = errors.Join(err, f.Close()); err == nil {
				return path, nil
			}
			os.Remove(path)
			break
		}
	}
	return "", err
}

// userFolder reads a folder of user-dirs.dirs, where Linux writes their translated names: "XDG_DOWNLOAD_DIR", else home/usual.
func userFolder(home, key, usual string) string {
	config := os.Getenv("XDG_CONFIG_HOME")
	if config == "" {
		config = filepath.Join(home, ".config")
	}
	if f, err := os.Open(filepath.Join(config, "user-dirs.dirs")); err == nil {
		defer f.Close()
		for lines := bufio.NewScanner(f); lines.Scan(); {
			if v, ok := strings.CutPrefix(strings.TrimSpace(lines.Text()), key+"="); ok {
				return strings.ReplaceAll(strings.Trim(v, `"`), "$HOME", home)
			}
		}
	}
	return filepath.Join(home, usual)
}
