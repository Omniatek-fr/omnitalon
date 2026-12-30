package sandbox

import "errors"

// For the tests of this package and of sandbox_test, which may import the packages that use the sandbox.

// RefuseFile, in the working folder of a child of the tests, holds the size over which RefuseMemoryOver refuses.
const RefuseFile = "refuse-memory-over"

// RefuseMemoryOver plays a PC that has no memory left for a guest larger than limit.
func RefuseMemoryOver(limit int) {
	commitGuest = func(reserved []byte, from, to int) error {
		if to > limit {
			return errors.New("no memory left on this PC")
		}
		return commitMemory(reserved[from:to])
	}
}

func SharedCache() string { return cacheDir }
