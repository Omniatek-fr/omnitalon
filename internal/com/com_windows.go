package com

import (
	"fmt"
	"runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var coCreateInstance = windows.NewLazySystemDLL("ole32.dll").NewProc("CoCreateInstance")

// Result is an HRESULT that says a failure.
type Result uint32

func (r Result) Error() string { return fmt.Sprintf("0x%08x", uint32(r)) }

// Object is a pointer to an interface. Call names a method by its position in the table of the interface: IUnknown takes 0 to 2.
type Object struct{ P unsafe.Pointer }

const (
	queryInterface = 0
	release        = 2
)

// Create makes an object. The thread is locked and COM is initialized on it (Start).
func Create(class, iface *windows.GUID) (Object, error) {
	var o Object
	r, _, _ := coCreateInstance.Call(uintptr(unsafe.Pointer(class)), 0, 1, // CLSCTX_INPROC_SERVER
		uintptr(unsafe.Pointer(iface)), uintptr(unsafe.Pointer(&o.P)))
	if int32(r) < 0 || o.P == nil {
		return o, fmt.Errorf("CoCreateInstance: %w", Result(r))
	}
	return o, nil
}

// Start locks the goroutine to its thread and initializes COM there, until end.
func Start() (end func()) {
	runtime.LockOSThread()
	// Already initialized in another mode (RPC_E_CHANGED_MODE) is fine: COM is usable.
	err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED|windows.COINIT_DISABLE_OLE1DDE)
	return func() {
		if err == nil {
			windows.CoUninitialize()
		}
		runtime.UnlockOSThread()
	}
}

// Call keeps alive, and in place, what its arguments point to.
//
//go:uintptrescapes
func (o Object) Call(method int, args ...uintptr) error {
	table := *(*unsafe.Pointer)(o.P)
	fn := *(*uintptr)(unsafe.Add(table, method*int(unsafe.Sizeof(uintptr(0)))))
	r, _, _ := syscall.SyscallN(fn, append([]uintptr{uintptr(o.P)}, args...)...)
	if int32(r) < 0 {
		return fmt.Errorf("method %d: %w", method, Result(r))
	}
	return nil
}

// As gives another interface of the same object.
func (o Object) As(iface *windows.GUID) (Object, error) {
	var other Object
	err := o.Call(queryInterface, uintptr(unsafe.Pointer(iface)), uintptr(unsafe.Pointer(&other.P)))
	return other, err
}

// SetText calls a method whose first argument is a text.
func (o Object) SetText(method int, text string, more ...uintptr) error {
	p, err := windows.UTF16PtrFromString(text)
	if err != nil {
		return err
	}
	err = o.Call(method, append([]uintptr{uintptr(unsafe.Pointer(p))}, more...)...)
	runtime.KeepAlive(p)
	return err
}

func (o Object) Release() { o.Call(release) }
