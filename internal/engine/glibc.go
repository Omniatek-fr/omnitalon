package engine

import (
	"fmt"

	"github.com/Omniatek-fr/omnitalon/internal/fault"
)

// readGlibc returns the glibc version of this system; ok is false on Windows and when it cannot be read. Tests replace it.
var readGlibc = systemGlibc

// CheckGlibc returns an "engine.glibc" fault when this Linux has a glibc older than the variant needs, before anything is
// downloaded. It returns nil on Windows and when the version cannot be read: the start of the engine then tells.
func CheckGlibc(v Variant) *fault.Fault {
	major, minor, ok := readGlibc()
	needMajor, needMinor := MinGlibc(v)
	if !ok || needMajor == 0 || major > needMajor || (major == needMajor && minor >= needMinor) {
		return nil
	}
	return fault.New("engine.glibc", nil, "found", fmt.Sprintf("%d.%d", major, minor), "need", fmt.Sprintf("%d.%d", needMajor, needMinor),
		"variant", string(v))
}
