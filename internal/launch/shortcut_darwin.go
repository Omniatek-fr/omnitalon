package launch

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

// CreateShortcut writes a small application on the desktop and returns its path. macOS asks the user before a program writes
// there: after a refusal, it goes to the applications of the user, where Spotlight and Launchpad find it.
func CreateShortcut(s Shortcut) (string, error) {
	if err := checkShortcut(s); err != nil {
		return "", err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	name := fileName(s.Name) + ".app"
	if s.Dir != "" {
		path := filepath.Join(s.Dir, name)
		return path, writeBundle(path, s)
	}
	path := filepath.Join(home, "Desktop", name)
	if err := writeBundle(path, s); !errors.Is(err, fs.ErrPermission) {
		return path, err
	}
	path = filepath.Join(home, "Applications", name)
	return path, writeBundle(path, s)
}
