package hardware

import (
	"cmp"
	"fmt"
	"strings"
)

// Line is the PC in one line, for the log. -1: not read. The programs of the user are counted, not named.
func (m Machine) Line() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s, %s, %d threads, memory %d MiB free of %d, disk %d MiB free", cmp.Or(m.OSVersion, m.OS), cmp.Or(m.CPU, "unknown processor"),
		m.Threads, m.RAMFreeMiB, m.RAMTotalMiB, m.DiskFreeMiB)
	for _, c := range m.Cards {
		fmt.Fprintf(&b, "; card %s %s (%s, %s), %d MiB free of %d, load %d %%", c.ID, c.Name, c.Vendor, c.Kind, c.FreeMiB, c.TotalMiB, c.UtilPct)
		if c.Source != "" {
			b.WriteString(", read by " + c.Source)
		}
	}
	switch {
	case m.CardsUnread:
		b.WriteString("; the cards cannot be read")
	case len(m.Cards) == 0:
		b.WriteString("; no card")
	}
	if m.Driver != "" || m.CUDA != "" {
		fmt.Fprintf(&b, "; driver %s, CUDA %s", m.Driver, m.CUDA)
	}
	if n := len(m.Programs); n > 0 {
		fmt.Fprintf(&b, "; %d programs on the cards", n)
	}
	return b.String()
}
