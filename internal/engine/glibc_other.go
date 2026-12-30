//go:build !linux

package engine

func systemGlibc() (major, minor int, ok bool) { return 0, 0, false }
