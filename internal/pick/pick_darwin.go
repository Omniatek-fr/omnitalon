package pick

import (
	"context"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// The texts are arguments, never a part of the script. "choose folder" of AppleScript opens its window without the keyboard and
// with an empty list while the browser is in front: the script opens the panel itself, above the other windows, and needs no
// permission for that. Every file can be chosen: a filter may leave in gray an extension that no installed program declares,
// and the server checks that the file is a model. A cancel prints nothing.
const script = `function run(argv) {
	ObjC.import("AppKit");
	const [kind, start, title] = argv, app = $.NSApplication.sharedApplication, panel = $.NSOpenPanel.openPanel;
	app.setActivationPolicy($.NSApplicationActivationPolicyAccessory);
	panel.canChooseDirectories = panel.canCreateDirectories = kind === "folder";
	panel.canChooseFiles = kind !== "folder";
	panel.message = $(title);
	if (start) panel.directoryURL = $.NSURL.fileURLWithPath($(start));
	panel.level = $.NSModalPanelWindowLevel;
	app.activateIgnoringOtherApps(true);
	return panel.runModal == $.NSModalResponseOK ? panel.URL.path.js : "";
}`

// can is false over SSH: launchd calls "Aqua" the session of a user who sits at the Mac.
var can = sync.OnceValue(func() bool {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	session, err := exec.CommandContext(ctx, "/bin/launchctl", "managername").Output()
	return err != nil || strings.TrimSpace(string(session)) == "Aqua"
})

func open(ctx context.Context, what, start, title string) (string, error) {
	path, _, _, err := command(ctx, "/usr/bin/osascript", "-l", "JavaScript", "-e", script, what, start, title)
	return path, err
}
