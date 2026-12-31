package engine

import "github.com/Omniatek-fr/omnitalon/internal/hardware"

func systemMac() (mac, bool) {
	var m mac
	m.apple, m.translated = hardware.AppleChip()
	m.major, m.minor, _ = hardware.MacOS()
	return m, true
}
