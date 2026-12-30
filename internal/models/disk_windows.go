package models

import "golang.org/x/sys/windows"

// diskFree returns the free space for the user where dir is, or of its closest existing parent; -1 when unknown.
func diskFree(dir string) int64 {
	for d := dir; ; d = parent(d) {
		p, err := windows.UTF16PtrFromString(d)
		if err == nil {
			var avail, total, free uint64
			if windows.GetDiskFreeSpaceEx(p, &avail, &total, &free) == nil {
				return int64(avail)
			}
		}
		if parent(d) == d {
			return -1
		}
	}
}
