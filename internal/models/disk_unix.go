//go:build !windows

package models

import "syscall"

// diskFree returns the free space for the user where dir is, or of its closest existing parent; -1 when unknown.
func diskFree(dir string) int64 {
	for d := dir; ; d = parent(d) {
		var s syscall.Statfs_t
		if err := syscall.Statfs(d, &s); err == nil {
			return int64(s.Bavail) * int64(s.Bsize)
		}
		if parent(d) == d {
			return -1
		}
	}
}
