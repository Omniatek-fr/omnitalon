// Package pick opens the window of the system to choose a folder or a model: a web page never learns a full path.
//
// Windows: IFileOpenDialog. macOS: osascript. Linux: zenity, else kdialog.
package pick

import (
	"context"
	"os"
	"path/filepath"
)

// What the user chooses.
const (
	Folder = "folder"
	Model  = "model" // a .gguf file
)

// Can tells whether a window can open here. The answer may change on Linux, when the user installs one of the programs.
func Can() bool { return can() }

// Open opens the window and waits for the user. The path is empty when the user cancels. The end of ctx closes the window and
// gives its error. start is where the window opens: a folder, or anything under it, existing or not; empty: the system decides.
func Open(ctx context.Context, what, start, title string) (path string, err error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	path, err = open(ctx, what, existing(start), title)
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	return path, err
}

// existing is the nearest folder that is there, or nothing.
func existing(path string) string {
	for filepath.IsAbs(path) {
		if info, err := os.Stat(path); err == nil && info.IsDir() {
			return path
		}
		up := filepath.Dir(path)
		if up == path {
			break
		}
		path = up
	}
	return ""
}
