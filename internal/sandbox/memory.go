package sandbox

import (
	"fmt"
	"os"

	"github.com/tetratelabs/wazero/experimental"
)

// guestMemory gives each instance its own pages of the system. The heap of Go would keep the size of the largest guest of
// each runtime, and the two of them would not fit in the limit of the child. Here the whole range is only reserved: the
// pages count when the guest grows into them, they never move, and they go back to the system when the instance closes.
//
// wazero asks it for the memory of the instance: it is its own allocator.
type guestMemory struct {
	reserved []byte // as large as the guest may grow
	used     int

	// The system refused pages that the guest was allowed to have: the PC lacks memory. The guest cannot tell this from
	// its own limit, and sees a MemoryError in both cases.
	refused bool
}

// commitGuest gives the bytes from..to of a guest their pages. It is a variable for the tests.
var commitGuest = func(reserved []byte, from, to int) error { return commitMemory(reserved[from:to]) }

// newGuestMemory commits what the guest needs to start, because wazero panics when it does not get it.
func newGuestMemory(minimum, maximum int) (*guestMemory, error) {
	reserved, err := reserveMemory(maximum)
	if err != nil {
		return nil, err
	}
	m := &guestMemory{reserved: reserved}
	if err := m.commit(minimum); err != nil {
		m.Free()
		return nil, err
	}
	return m, nil
}

func (m *guestMemory) commit(size int) error {
	if size <= m.used {
		return nil
	}
	if err := commitGuest(m.reserved, m.used, size); err != nil {
		return err
	}
	m.used = size
	return nil
}

func (m *guestMemory) Allocate(_, _ uint64) experimental.LinearMemory { return m }

func (m *guestMemory) Reallocate(size uint64) []byte {
	if size > uint64(len(m.reserved)) {
		return nil
	}
	if m.commit(int(size)) != nil {
		m.refused = true
		return nil // the guest sees that it has no memory left
	}
	return m.reserved[:size:size]
}

func (m *guestMemory) Free() {
	if m.reserved != nil {
		if err := releaseMemory(m.reserved); err != nil {
			fmt.Fprintf(os.Stderr, "mémoire non rendue au système : %v\n", err) // the parent shows it if the child fails
		}
		m.reserved = nil
	}
}
