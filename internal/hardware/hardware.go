// Package hardware reads what matters on this PC: cards, memory, processor, disk, and the programs using a card.
// A value that cannot be read is -1, never 0.
package hardware

// Kinds of card memory.
const (
	Dedicated = "dedicated" // memory of its own
	Shared    = "shared"    // memory taken from the PC (integrated card)
)

type Card struct {
	ID       string `json:"id"` // PCI address "0000:03:00.0", or a LUID on Windows
	Name     string `json:"name"`
	Vendor   string `json:"vendor"` // "nvidia" | "amd" | "intel" | "other"
	Kind     string `json:"kind"`
	Source   string `json:"source"` // where the memory values come from: "nvidia-smi", "dxgi+pdh", "sysfs"...
	TotalMiB int    `json:"total_mib"`
	FreeMiB  int    `json:"free_mib"` // free for the whole PC, not for one program
	UtilPct  int    `json:"util_pct"`
	TempC    int    `json:"temp_c"`
}

type Program struct {
	Name    string `json:"name"`
	UsedMiB int    `json:"used_mib"`
}

type Machine struct {
	OS          string    `json:"os"` // "windows" | "linux"
	OSVersion   string    `json:"os_version"`
	CPU         string    `json:"cpu"`
	Threads     int       `json:"threads"`
	RAMTotalMiB int       `json:"ram_total_mib"`
	RAMFreeMiB  int       `json:"ram_free_mib"`
	DiskFreeMiB int       `json:"disk_free_mib"` // of the models folder
	Cards       []Card    `json:"cards"`
	CardsUnread bool      `json:"cards_unread,omitempty"` // the reading failed and found no card: there may be one
	Programs    []Program `json:"programs"`
	Driver      string    `json:"driver"`    // NVIDIA driver, "" when unknown
	CUDA        string    `json:"cuda"`      // highest CUDA version the driver announces, "" when unknown
	Monitored   bool      `json:"monitored"` // every dedicated card has a readable free memory
}

// Best returns the dedicated card with the most memory, or nil.
func (m Machine) Best() *Card {
	var best *Card
	for i := range m.Cards {
		c := &m.Cards[i]
		if c.Kind == Dedicated && (best == nil || c.TotalMiB > best.TotalMiB) {
			best = c
		}
	}
	return best
}
