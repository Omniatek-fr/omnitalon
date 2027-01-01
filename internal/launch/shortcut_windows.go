//go:build windows

package launch

import (
	"errors"
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"

	"github.com/Omniatek-fr/omnitalon/internal/com"
)

// The interfaces are those of the Windows headers (shobjidl.h, objidl.h): IShellLinkW, IPersistFile.
var (
	clsidShellLink = windows.GUID{Data1: 0x00021401, Data2: 0, Data3: 0, Data4: [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
	iidShellLinkW  = windows.GUID{Data1: 0x000214F9, Data2: 0, Data3: 0, Data4: [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
	iidPersistFile = windows.GUID{Data1: 0x0000010B, Data2: 0, Data3: 0, Data4: [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
)

// Position of the methods in the table of each interface.
const (
	// IShellLinkW
	mSetDescription      = 7
	mSetWorkingDirectory = 9
	mSetArguments        = 11
	mSetIconLocation     = 17
	mSetPath             = 20
	// IPersistFile
	mSave = 6
)

// CreateShortcut writes a .lnk file with COM (IShellLink) and returns its path. The desktop is the one Windows
// reports, which can be redirected to OneDrive.
func CreateShortcut(s Shortcut) (string, error) {
	if err := checkShortcut(s); err != nil {
		return "", err
	}
	dir := s.Dir
	if dir == "" {
		d, err := windows.KnownFolderPath(windows.FOLDERID_Desktop, 0)
		if err != nil {
			return "", err
		}
		dir = d
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	path := filepath.Join(dir, fileName(s.Name)+".lnk")
	defer com.Start()()
	link, err := com.Create(&clsidShellLink, &iidShellLinkW)
	if err != nil {
		return "", err
	}
	defer link.Release()

	err = errors.Join(
		link.SetText(mSetPath, s.Program),
		link.SetText(mSetArguments, windows.ComposeCommandLine(s.Args)),
		link.SetText(mSetWorkingDirectory, filepath.Dir(s.Program)),
		link.SetText(mSetDescription, "Omnitalon - "+s.Name),
	)
	if s.Icon != "" {
		err = errors.Join(err, link.SetText(mSetIconLocation, s.Icon, 0))
	}
	if err != nil {
		return "", err
	}
	file, err := link.As(&iidPersistFile)
	if err != nil {
		return "", err
	}
	defer file.Release()
	return path, file.SetText(mSave, path, 1)
}
