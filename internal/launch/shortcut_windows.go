//go:build windows

package launch

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The interfaces are those of the Windows headers (shobjidl.h, objidl.h): IShellLinkW, IPersistFile.
var (
	clsidShellLink = windows.GUID{Data1: 0x00021401, Data2: 0, Data3: 0, Data4: [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
	iidShellLinkW  = windows.GUID{Data1: 0x000214F9, Data2: 0, Data3: 0, Data4: [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
	iidPersistFile = windows.GUID{Data1: 0x0000010B, Data2: 0, Data3: 0, Data4: [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
	ole32          = windows.NewLazySystemDLL("ole32.dll")
	coCreate       = ole32.NewProc("CoCreateInstance")
)

// Position of the methods in the table of each interface: IUnknown takes 0 to 2.
const (
	mQueryInterface = 0
	mRelease        = 2
	// IShellLinkW
	mSetDescription      = 7
	mSetWorkingDirectory = 9
	mSetArguments        = 11
	mSetIconLocation     = 17
	mSetPath             = 20
	// IPersistFile
	mSave = 6
)

type object struct{ p unsafe.Pointer }

func (o object) call(method int, args ...uintptr) error {
	table := *(*unsafe.Pointer)(o.p)
	fn := *(*uintptr)(unsafe.Add(table, method*int(unsafe.Sizeof(uintptr(0)))))
	r, _, _ := syscall.SyscallN(fn, append([]uintptr{uintptr(o.p)}, args...)...)
	runtime.KeepAlive(o)
	if int32(r) < 0 {
		return fmt.Errorf("method %d failed: 0x%08x", method, uint32(r))
	}
	return nil
}

func (o object) release() { o.call(mRelease) }

func wide(s string) (uintptr, *uint16, error) {
	p, err := windows.UTF16PtrFromString(s)
	return uintptr(unsafe.Pointer(p)), p, err
}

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
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	// Already initialized in another mode (RPC_E_CHANGED_MODE) is fine: COM is usable.
	if err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED); err == nil {
		defer windows.CoUninitialize()
	}
	var link object
	r, _, _ := coCreate.Call(uintptr(unsafe.Pointer(&clsidShellLink)), 0, 1, // CLSCTX_INPROC_SERVER
		uintptr(unsafe.Pointer(&iidShellLinkW)), uintptr(unsafe.Pointer(&link.p)))
	if int32(r) < 0 || link.p == nil {
		return "", fmt.Errorf("CoCreateInstance: 0x%08x", uint32(r))
	}
	defer link.release()

	set := func(method int, text string, more ...uintptr) error {
		ptr, keep, err := wide(text)
		if err != nil {
			return err
		}
		err = link.call(method, append([]uintptr{ptr}, more...)...)
		runtime.KeepAlive(keep)
		return err
	}
	err := errors.Join(
		set(mSetPath, s.Program),
		set(mSetArguments, windows.ComposeCommandLine(s.Args)),
		set(mSetWorkingDirectory, filepath.Dir(s.Program)),
		set(mSetDescription, "Omnitalon - "+s.Name),
	)
	if s.Icon != "" {
		err = errors.Join(err, set(mSetIconLocation, s.Icon, 0))
	}
	if err != nil {
		return "", err
	}
	var file object
	if err := link.call(mQueryInterface, uintptr(unsafe.Pointer(&iidPersistFile)), uintptr(unsafe.Pointer(&file.p))); err != nil {
		return "", err
	}
	defer file.release()
	ptr, keep, err := wide(path)
	if err != nil {
		return "", err
	}
	err = file.call(mSave, ptr, 1)
	runtime.KeepAlive(keep)
	return path, err
}
