package main

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

// french reads the variables of the terminal, then the settings of the Mac: a program opened by the Finder has no variable.
func french() bool {
	lang := cmp.Or(os.Getenv("LC_ALL"), os.Getenv("LC_MESSAGES"), os.Getenv("LANG"))
	if lang == "" {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		b, _ := exec.CommandContext(ctx, "/usr/bin/defaults", "read", "-g", "AppleLocale").Output()
		lang = strings.TrimSpace(string(b))
	}
	return isFrench(lang)
}

// tellError writes in the terminal, or shows a window when there is none. The text is an argument, never a part of the script.
func tellError(text string) {
	fmt.Fprintln(os.Stderr, text)
	if _, err := unix.IoctlGetTermios(int(os.Stderr.Fd()), unix.TIOCGETA); err == nil || os.Getenv("LANG") != "" || os.Getenv("SSH_CONNECTION") != "" {
		return
	}
	exec.Command("/usr/bin/osascript", "-e", "on run argv", "-e", `display alert "Omnitalon" message (item 1 of argv)`, "-e", "end run", text).Start()
}
