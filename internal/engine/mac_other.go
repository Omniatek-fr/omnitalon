//go:build !darwin

package engine

func systemMac() (mac, bool) { return mac{}, false }
