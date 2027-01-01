package pick

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/Omniatek-fr/omnitalon/internal/com"
)

// IFileOpenDialog, IShellItem: shobjidl_core.h.
var (
	clsidFileOpenDialog = windows.GUID{Data1: 0xdc1c5a9c, Data2: 0xe88a, Data3: 0x4dde, Data4: [8]byte{0xa5, 0xa1, 0x60, 0xf8, 0x2a, 0x20, 0xae, 0xf7}}
	iidFileOpenDialog   = windows.GUID{Data1: 0xd57c7288, Data2: 0xd4ad, Data3: 0x4768, Data4: [8]byte{0xbe, 0x02, 0x9d, 0x96, 0x95, 0x32, 0xd9, 0x60}}
	iidShellItem        = windows.GUID{Data1: 0x43826d1e, Data2: 0xe718, Data3: 0x42ee, Data4: [8]byte{0xbc, 0x55, 0xa1, 0xe2, 0x61, 0xc3, 0x7b, 0xfe}}

	shell32       = windows.NewLazySystemDLL("shell32.dll")
	itemFromPath  = shell32.NewProc("SHCreateItemFromParsingName")
	user32        = windows.NewLazySystemDLL("user32.dll")
	findWindowEx  = user32.NewProc("FindWindowExW")
	windowEnabled = user32.NewProc("IsWindowEnabled")
	postMessage   = user32.NewProc("PostMessageW")
	setThreadDPI  = user32.NewProc("SetThreadDpiAwarenessContext")
	windowStation = user32.NewProc("GetProcessWindowStation")
	objectInfo    = user32.NewProc("GetUserObjectInformationW")
)

// Position of the methods in the table of each interface.
const (
	// IFileOpenDialog
	mShow         = 3
	mSetFileTypes = 4
	mSetOptions   = 9
	mGetOptions   = 10
	mSetFolder    = 12
	mSetTitle     = 17
	mGetResult    = 20
	// IShellItem
	mGetDisplayName = 5
)

const (
	fosNoChangeDir     = 0x8
	fosPickFolders     = 0x20
	fosForceFileSystem = 0x40
	fosPathMustExist   = 0x800
	fosFileMustExist   = 0x1000

	sigdnFileSysPath = 0x80058000
	canceled         = com.Result(0x800704c7) // HRESULT_FROM_WIN32(ERROR_CANCELLED)

	wmClose         = 0x0010
	perMonitorAware = ^uintptr(3) // DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2 is -4
)

// can looks for a desktop: a service or an SSH session has none that shows.
func can() bool {
	var flags struct {
		inherit, reserved int32
		flags             uint32
	}
	station, _, _ := windowStation.Call()
	ok, _, _ := objectInfo.Call(station, 1, uintptr(unsafe.Pointer(&flags)), unsafe.Sizeof(flags), 0) // UOI_FLAGS
	return ok == 0 || flags.flags&1 != 0                                                              // WSF_VISIBLE
}

func open(ctx context.Context, what, start, title string) (path string, err error) {
	done := make(chan struct{})
	go func() { // on a thread of its own, which keeps nothing of the window
		defer close(done)
		path, err = show(ctx, what, start, title)
	}()
	<-done
	return path, err
}

func show(ctx context.Context, what, start, title string) (string, error) {
	owner := windows.GetForegroundWindow() // the browser, where the user has just clicked: the window opens in front of it
	defer com.Start()()
	if setThreadDPI.Find() == nil { // Windows 10 1607: a sharp text on a screen that is enlarged
		if before, _, _ := setThreadDPI.Call(perMonitorAware); before != 0 {
			defer setThreadDPI.Call(before)
		}
	}
	dialog, err := com.Create(&clsidFileOpenDialog, &iidFileOpenDialog)
	if err != nil {
		return "", err
	}
	defer dialog.Release()

	var options uint32
	err = dialog.Call(mGetOptions, uintptr(unsafe.Pointer(&options)))
	options |= fosNoChangeDir | fosForceFileSystem | fosPathMustExist
	if what == Folder {
		options |= fosPickFolders
	} else {
		options |= fosFileMustExist
		var filter struct{ name, pattern *uint16 } // COMDLG_FILTERSPEC
		filter.name, _ = windows.UTF16PtrFromString("GGUF (*.gguf)")
		filter.pattern, _ = windows.UTF16PtrFromString("*.gguf")
		err = errors.Join(err, dialog.Call(mSetFileTypes, 1, uintptr(unsafe.Pointer(&filter))))
	}
	err = errors.Join(err, dialog.Call(mSetOptions, uintptr(options)), dialog.SetText(mSetTitle, title))
	if err != nil {
		return "", err
	}
	if from, err := item(start); err == nil { // else where Windows wants
		defer from.Release()
		dialog.Call(mSetFolder, uintptr(from.P))
	}

	// The methods of the dialog belong to this thread, which waits for the user: another one closes its windows.
	thread, shown := windows.GetCurrentThreadId(), make(chan struct{})
	defer close(shown)
	go func() {
		select {
		case <-ctx.Done():
		case <-shown:
			return
		}
		for { // again and again: the window may not be there yet, or may have opened a message of its own
			closeDialogs(thread)
			select {
			case <-shown:
				return
			case <-time.After(100 * time.Millisecond):
			}
		}
	}()
	if err := dialog.Call(mShow, uintptr(owner)); errors.Is(err, canceled) {
		return "", nil
	} else if err != nil {
		return "", fmt.Errorf("IFileOpenDialog: %w", err)
	}

	var chosen com.Object
	if err := dialog.Call(mGetResult, uintptr(unsafe.Pointer(&chosen.P))); err != nil {
		return "", err
	}
	defer chosen.Release()
	var name *uint16
	if err := chosen.Call(mGetDisplayName, sigdnFileSysPath, uintptr(unsafe.Pointer(&name))); err != nil {
		return "", err
	}
	defer windows.CoTaskMemFree(unsafe.Pointer(name))
	return windows.UTF16PtrToString(name), nil
}

// item is the shell item of a folder.
func item(path string) (com.Object, error) {
	var o com.Object
	p, err := windows.UTF16PtrFromString(path)
	if err != nil || path == "" {
		return o, errors.Join(err, windows.ERROR_PATH_NOT_FOUND)
	}
	r, _, _ := itemFromPath.Call(uintptr(unsafe.Pointer(p)), 0, uintptr(unsafe.Pointer(&iidShellItem)), uintptr(unsafe.Pointer(&o.P)))
	runtime.KeepAlive(p)
	if int32(r) < 0 || o.P == nil {
		return o, com.Result(r)
	}
	return o, nil
}

// closeDialogs asks the dialogs of a thread to close, as their cross does. One that waits for a message of its own is disabled:
// the message goes first.
func closeDialogs(thread uint32) {
	class, err := windows.UTF16PtrFromString("#32770")
	if err != nil {
		return
	}
	for window := uintptr(0); ; {
		window, _, _ = findWindowEx.Call(0, window, uintptr(unsafe.Pointer(class)), 0)
		if window == 0 {
			return
		}
		if of, _ := windows.GetWindowThreadProcessId(windows.HWND(window), nil); of != thread {
			continue
		}
		if enabled, _, _ := windowEnabled.Call(window); enabled != 0 {
			postMessage.Call(window, wmClose, 0, 0)
		}
	}
}
