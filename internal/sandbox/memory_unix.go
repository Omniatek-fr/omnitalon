//go:build !windows

package sandbox

import "syscall"

// Linux: pages without any right do not count in RLIMIT_DATA, writable ones do. macOS counts the pages that were written.

func reserveMemory(size int) ([]byte, error) {
	return syscall.Mmap(-1, 0, size, syscall.PROT_NONE, syscall.MAP_PRIVATE|syscall.MAP_ANON)
}

func commitMemory(part []byte) error {
	return syscall.Mprotect(part, syscall.PROT_READ|syscall.PROT_WRITE)
}

func releaseMemory(all []byte) error { return syscall.Munmap(all) }
