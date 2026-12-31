package main

import (
	"os"
	"os/exec"
	"strings"
	"syscall"
)

// leaveFinder starts the program again, apart from the application, and says that this one may end. macOS does not start an
// application that still runs: without this, opening Omnitalon again after its page was closed would show nothing. The parent
// of an application opened by the Finder, Spotlight or "open" is launchd. The new program is in a session of its own, because
// launchd may end the process group of an application that has ended.
func leaveFinder() bool {
	if len(os.Args) > 1 || os.Getppid() != 1 {
		return false
	}
	self, err := os.Executable()
	if err != nil || !strings.Contains(self, ".app/Contents/MacOS/") {
		return false
	}
	cmd := exec.Command(self, "--port=0") // the default port: with an option, the new program does not come here
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	return cmd.Start() == nil
}
