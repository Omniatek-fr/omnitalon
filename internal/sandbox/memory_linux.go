package sandbox

import "syscall"

// Pages without any right do not count in RLIMIT_DATA, writable ones do.

func reserveMemory(size int) ([]byte, error) {
	return syscall.Mmap(-1, 0, size, syscall.PROT_NONE, syscall.MAP_PRIVATE|syscall.MAP_ANON)
}

func commitMemory(part []byte) error {
	return syscall.Mprotect(part, syscall.PROT_READ|syscall.PROT_WRITE)
}

func releaseMemory(all []byte) error { return syscall.Munmap(all) }
