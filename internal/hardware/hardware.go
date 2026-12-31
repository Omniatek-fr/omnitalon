// Package hardware reads what matters on this PC: cards, memory, processor, disk, and the programs using a card.
// A value that cannot be read is -1, never 0.
package hardware

// Kinds of card memory.
const (
	Dedicated = "dedicated" // memory of its own
	Shared    = "shared"    // memory taken from the PC (integrated card)
	Unified   = "unified"   // the memory of a Mac, as fast for its card as for its processor: usable, and the same as the RAM
)

type Card struct {
	ID       string `json:"id"` // PCI address "0000:03:00.0", a LUID on Windows, or "apple"
	Name     string `json:"name"`
	Vendor   string `json:"vendor"` // "nvidia" | "amd" | "intel" | "apple" | "other"
	Kind     string `json:"kind"`
	Source   string `json:"source"`    // where the memory values come from: "nvidia-smi", "dxgi+pdh", "sysfs"...
	TotalMiB int    `json:"total_mib"` // on a Mac: what macOS lets the card take
	FreeMiB  int    `json:"free_mib"`  // free for the whole PC, not for one program
	UtilPct  int    `json:"util_pct"`
	TempC    int    `json:"temp_c"`
}

// Usable tells whether models compute on the card.
func (c Card) Usable() bool { return c.Kind == Dedicated || c.Kind == Unified }

type Program struct {
	Name    string `json:"name"`
	UsedMiB int    `json:"used_mib"`
}

type Machine struct {
	OS          string    `json:"os"` // "windows" | "linux" | "darwin"
	OSVersion   string    `json:"os_version"`
	CPU         string    `json:"cpu"`
	Threads     int       `json:"threads"`
	FastCores   int       `json:"fast_cores,omitempty"` // performance cores of an Apple chip, 0 elsewhere
	RAMTotalMiB int       `json:"ram_total_mib"`
	RAMFreeMiB  int       `json:"ram_free_mib"`
	DiskFreeMiB int       `json:"disk_free_mib"` // of the models folder
	Cards       []Card    `json:"cards"`
	CardsUnread bool      `json:"cards_unread,omitempty"` // the reading failed and found no card: there may be one
	Programs    []Program `json:"programs"`
	Driver      string    `json:"driver"`    // NVIDIA driver, "" when unknown
	CUDA        string    `json:"cuda"`      // highest CUDA version the driver announces, "" when unknown
	Monitored   bool      `json:"monitored"` // every usable card has a readable free memory
}

// Best returns the usable card with the most memory, or nil.
func (m Machine) Best() *Card {
	var best *Card
	for i := range m.Cards {
		c := &m.Cards[i]
		if c.Usable() && (best == nil || c.TotalMiB > best.TotalMiB) {
			best = c
		}
	}
	return best
}

// Held is the memory in use where the models go, and its size. On a Mac it is the whole memory: the part of the card is the same.
func (m Machine) Held(c Card) (usedMiB, totalMiB int) {
	if c.Kind == Unified {
		c.TotalMiB, c.FreeMiB = m.RAMTotalMiB, m.RAMFreeMiB
	}
	return used(c), c.TotalMiB
}
