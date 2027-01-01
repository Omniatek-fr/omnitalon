package pick

import (
	"context"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// appears waits for a dialog with this title that shows.
func appears(ctx context.Context, title string) bool {
	class, _ := windows.UTF16PtrFromString("#32770")
	name, _ := windows.UTF16PtrFromString(title)
	for ctx.Err() == nil {
		window, _, _ := findWindowEx.Call(0, 0, uintptr(unsafe.Pointer(class)), uintptr(unsafe.Pointer(name)))
		if window != 0 && windows.IsWindowVisible(windows.HWND(window)) {
			return true
		}
		time.Sleep(50 * time.Millisecond)
	}
	return false
}
