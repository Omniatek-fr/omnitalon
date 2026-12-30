package sandbox

import (
	"fmt"
	"unsafe"
)

const (
	memCommit     = 0x1000
	memReserve    = 0x2000
	memRelease    = 0x8000
	pageNoAccess  = 0x01
	pageReadWrite = 0x04
)

var (
	procVirtualAlloc = kernel32.NewProc("VirtualAlloc")
	procVirtualFree  = kernel32.NewProc("VirtualFree")
)

// The Job counts committed pages, not reserved ones.

func reserveMemory(size int) ([]byte, error) {
	address, _, e := procVirtualAlloc.Call(0, uintptr(size), memReserve, pageNoAccess)
	if address == 0 {
		return nil, fmt.Errorf("VirtualAlloc: %w", e)
	}
	// The address is outside the heap of Go: the detour tells vet that this conversion is wanted.
	return unsafe.Slice(*(**byte)(unsafe.Pointer(&address)), size), nil
}

func commitMemory(part []byte) error {
	r, _, e := procVirtualAlloc.Call(uintptr(unsafe.Pointer(&part[0])), uintptr(len(part)), memCommit, pageReadWrite)
	if r == 0 {
		return fmt.Errorf("VirtualAlloc: %w", e)
	}
	return nil
}

func releaseMemory(all []byte) error {
	r, _, e := procVirtualFree.Call(uintptr(unsafe.Pointer(&all[0])), 0, memRelease)
	if r == 0 {
		return fmt.Errorf("VirtualFree: %w", e)
	}
	return nil
}
