package pick

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"strings"
)

// dialogs are the programs that open the window, in order.
var dialogs = []string{"zenity", "kdialog"}

func program() string {
	if os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
		return ""
	}
	for _, name := range dialogs {
		if path, err := exec.LookPath(name); err == nil {
			return path
		}
	}
	return ""
}

func can() bool { return program() != "" }

func open(ctx context.Context, what, start, title string) (string, error) {
	name := program()
	if name == "" {
		return "", errors.New("neither zenity nor kdialog, or no graphical session")
	}
	if start == "" {
		start, _ = os.UserHomeDir()
	}
	start = strings.TrimRight(start, "/") + "/" // zenity opens the parent without it
	var args []string
	if strings.HasSuffix(name, "zenity") {
		args = []string{"--file-selection", "--title=" + title, "--filename=" + start}
		if what == Folder {
			args = append(args, "--directory")
		} else {
			args = append(args, "--file-filter=GGUF (*.gguf) | *.gguf")
		}
	} else {
		args = []string{"--title", title}
		if what == Folder {
			args = append(args, "--getexistingdirectory", start)
		} else {
			args = append(args, "--getopenfilename", start, "GGUF (*.gguf)")
		}
	}
	path, said, code, err := command(ctx, name, args...)
	// Both end with 1 when the user cancels. GTK does too when it cannot reach the screen.
	if code == 1 && !strings.Contains(strings.ToLower(said), "open display") {
		return "", nil
	}
	return path, err
}
