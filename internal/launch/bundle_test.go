//go:build !windows

package launch

import (
	"encoding/xml"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestBundleRunsTheProgramAndGoesWhole(t *testing.T) {
	root := t.TempDir()
	said := filepath.Join(root, "said")
	program := filepath.Join(root, `it's a "Mac" $HOME`, "omnitalon")
	write(t, program, "#!/bin/sh\nprintf '[%s]' \"$@\" >"+said+".new && mv "+said+".new "+said+"\nsleep 1\n")
	os.Chmod(program, 0o755)
	icon := filepath.Join(root, "omnitalon.icns")
	write(t, icon, "icns")
	desktop := filepath.Join(root, "Desktop")
	path := filepath.Join(desktop, "Omnitalon - Q&A 4B.app")
	args := append(LaunchArgs(7), "--data", "/a b/c'd`$(x)")
	for range 2 { // the second one replaces the first
		if err := writeBundle(path, Shortcut{Name: "Q&A 4B", Program: program, Args: args, Icon: icon}); err != nil {
			t.Fatal(err)
		}
	}
	if out, err := exec.Command(filepath.Join(path, "Contents", "MacOS", "launch")).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	want := "[" + strings.Join(args, "][") + "]"
	for range 100 {
		if exists(said) {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if got, _ := os.ReadFile(said); string(got) != want {
		t.Errorf("the program received %s, want %s", got, want)
	}

	raw, err := os.ReadFile(filepath.Join(path, "Contents", "Info.plist"))
	if err != nil {
		t.Fatal(err)
	}
	var plist struct {
		Keys    []string `xml:"dict>key"`
		Strings []string `xml:"dict>string"`
	}
	if err := xml.Unmarshal(raw, &plist); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(plist.Keys, "LSUIElement") || !slices.Contains(plist.Strings, "Omnitalon - Q&A 4B") || !slices.Contains(plist.Strings, "omnitalon.icns") {
		t.Errorf("%s", raw)
	}

	// The uninstaller takes this bundle whole, and no other application.
	foreign := filepath.Join(desktop, "Omnitalon - mine.app")
	write(t, filepath.Join(foreign, "Contents", "Info.plist"), "user")
	link := filepath.Join(desktop, "Omnitalon - link.app")
	target := filepath.Join(root, "elsewhere")
	write(t, filepath.Join(target, "Contents", ownerFile), ownerText)
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if err := writeBundle(foreign, Shortcut{Name: "mine", Program: program}); err == nil {
		t.Error("the application of someone else was replaced")
	}
	r := Plan{Data: filepath.Join(root, "data"), Shortcuts: []string{path, foreign, link}}.Apply(KeepModels)
	if exists(path) || !exists(filepath.Join(foreign, "Contents", "Info.plist")) || !exists(filepath.Join(target, "Contents", ownerFile)) {
		t.Errorf("removed %v, kept %v", r.Removed, r.Kept)
	}
	if !slices.Contains(r.Removed, path) || !slices.Contains(r.Kept, foreign) {
		t.Errorf("removed %v, kept %v", r.Removed, r.Kept)
	}
}
