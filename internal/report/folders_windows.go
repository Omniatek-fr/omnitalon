package report

import "golang.org/x/sys/windows"

// folders asks Windows: Downloads and the desktop may be on another disk, or in OneDrive.
func folders() []string {
	var out []string
	for _, id := range []*windows.KNOWNFOLDERID{windows.FOLDERID_Downloads, windows.FOLDERID_Desktop, windows.FOLDERID_Profile} {
		if dir, err := windows.KnownFolderPath(id, 0); err == nil {
			out = append(out, dir)
		}
	}
	return out
}
