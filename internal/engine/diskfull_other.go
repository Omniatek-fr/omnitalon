//go:build !windows

package engine

import (
	"errors"
	"syscall"
)

// diskFull tells whether a write failed for lack of room or quota.
func diskFull(err error) bool {
	return errors.Is(err, syscall.ENOSPC) || errors.Is(err, syscall.EDQUOT)
}
