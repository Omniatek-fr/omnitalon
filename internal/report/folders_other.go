//go:build !windows

package report

import "os"

func folders() []string {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil
	}
	return []string{userFolder(home, "XDG_DOWNLOAD_DIR", "Downloads"), userFolder(home, "XDG_DESKTOP_DIR", "Desktop"), home}
}
