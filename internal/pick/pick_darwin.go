package pick

import (
	"context"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// The texts are arguments, never a part of the script. -128 is what AppleScript gives when the user cancels. osascript brings
// itself to the front: asking another program to do it would need a permission of macOS. Every file can be chosen: "of type"
// may leave in gray an extension that no installed program declares, and the server checks that the file is a model.
const script = `on run argv
	set {theKind, theStart, theTitle} to argv
	tell me to activate
	try
		if theKind is "folder" and theStart is "" then
			set theChoice to choose folder with prompt theTitle
		else if theKind is "folder" then
			set theChoice to choose folder with prompt theTitle default location (POSIX file theStart)
		else if theStart is "" then
			set theChoice to choose file with prompt theTitle
		else
			set theChoice to choose file with prompt theTitle default location (POSIX file theStart)
		end if
		return POSIX path of theChoice
	on error number -128
		return ""
	end try
end run`

// can is false over SSH: launchd calls "Aqua" the session of a user who sits at the Mac.
var can = sync.OnceValue(func() bool {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	session, err := exec.CommandContext(ctx, "/bin/launchctl", "managername").Output()
	return err != nil || strings.TrimSpace(string(session)) == "Aqua"
})

func open(ctx context.Context, what, start, title string) (string, error) {
	path, _, _, err := command(ctx, "/usr/bin/osascript", "-e", script, what, start, title)
	return path, err
}
