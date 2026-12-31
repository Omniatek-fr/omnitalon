package launch

import (
	"errors"
	"fmt"
	"hash/crc32"
	"os"
	"path/filepath"
	"strings"
)

// A shortcut of macOS is a small application: a folder that the Finder shows as one file. It holds an owner file, so that the
// uninstaller removes it whole, and never the application of someone else.

const bundleFolder = "Contents"

// writeBundle writes the application, in the place of the one this program wrote before.
func writeBundle(path string, s Shortcut) error {
	command, err := Command(Bash, Spec{Bin: s.Program, Args: s.Args})
	if err != nil {
		return err
	}
	var icon []byte
	if s.Icon != "" {
		if icon, err = os.ReadFile(s.Icon); err != nil {
			return err
		}
	}
	if _, err := os.Lstat(path); err == nil {
		if !ownedBundle(path) {
			return errors.New("another application has this name")
		}
		if err := os.RemoveAll(path); err != nil {
			return err
		}
	}
	files := []struct {
		name, text string
		mode       os.FileMode
	}{
		{ownerFile, ownerText, 0o644}, // the first one: what an interruption leaves can be removed
		{"Info.plist", bundleInfo(filepath.Base(path), len(icon) > 0), 0o644},
		{"MacOS/launch", bundleScript(command), 0o755},
		{"Resources/omnitalon.icns", string(icon), 0o644},
	}
	for _, f := range files {
		if f.text == "" {
			continue
		}
		file := filepath.Join(path, bundleFolder, filepath.FromSlash(f.name))
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(file, []byte(f.text), f.mode); err != nil {
			return err
		}
	}
	return nil
}

func ownedBundle(path string) bool {
	st, err := os.Lstat(path) // a link is not ours
	return err == nil && st.IsDir() && owned(filepath.Join(path, bundleFolder))
}

// bundleScript starts the program and ends at once: macOS does not open again an application that still runs, and the user may
// close the page then double click again. "set -m" gives the program a process group of its own: macOS may kill the one of an
// application that has ended.
func bundleScript(command string) string {
	return "#!/bin/sh\nset -m\n" + command + " </dev/null >/dev/null 2>&1 &\n"
}

// bundleInfo: each shortcut has its identifier, or macOS would take two of them for the same application. LSUIElement: nothing
// in the Dock. A script says nothing of its processor: without the last two keys, macOS asks to install Rosetta.
func bundleInfo(file string, icon bool) string {
	name := strings.TrimSuffix(file, ".app")
	image := ""
	if icon {
		image = "\t<key>CFBundleIconFile</key>\n\t<string>omnitalon.icns</string>\n"
	}
	return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>CFBundleIdentifier</key>
	<string>io.github.omniatek-fr.omnitalon.shortcut-%08x</string>
	<key>CFBundleName</key>
	<string>%s</string>
	<key>CFBundleExecutable</key>
	<string>launch</string>
%s	<key>CFBundleInfoDictionaryVersion</key>
	<string>6.0</string>
	<key>CFBundlePackageType</key>
	<string>APPL</string>
	<key>CFBundleShortVersionString</key>
	<string>1.0</string>
	<key>CFBundleVersion</key>
	<string>1</string>
	<key>LSUIElement</key>
	<true/>
	<key>LSRequiresNativeExecution</key>
	<true/>
	<key>LSArchitecturePriority</key>
	<array>
		<string>arm64</string>
	</array>
</dict>
</plist>
`, crc32.ChecksumIEEE([]byte(name)), strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(name), image)
}
