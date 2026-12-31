package engine

import (
	"fmt"
	"runtime"

	"github.com/Omniatek-fr/omnitalon/internal/fault"
)

// minMacOS is the oldest macOS the engine runs on: the minos that LC_BUILD_VERSION gives in llama-server and in every library
// of the b13368 archive.
var minMacOS = [2]int{13, 3}

// mac is what decides whether the engine runs on a Mac.
type mac struct {
	apple        bool // an Apple chip
	translated   bool // by Rosetta: this program was built for Intel
	major, minor int  // of macOS, 0 when it cannot be read
}

// CheckMac returns the fault of a Mac that no pinned engine suits, before anything is downloaded: engine.intel (with why
// "rosetta" when the chip is right and this program is not) or engine.macos (found, need). It returns nil on other systems.
func CheckMac() *fault.Fault {
	m, ok := systemMac()
	if !ok {
		return nil
	}
	return macFault(m, runtime.GOARCH)
}

func macFault(m mac, goarch string) *fault.Fault {
	switch {
	case !m.apple:
		return fault.New("engine.intel", nil)
	case m.translated || goarch != "arm64":
		return fault.New("engine.intel", nil, "why", "rosetta")
	case m.major > 0 && (m.major < minMacOS[0] || m.major == minMacOS[0] && m.minor < minMacOS[1]):
		return fault.New("engine.macos", nil, "found", fmt.Sprintf("%d.%d", m.major, m.minor), "need", fmt.Sprintf("%d.%d", minMacOS[0], minMacOS[1]))
	}
	return nil
}
