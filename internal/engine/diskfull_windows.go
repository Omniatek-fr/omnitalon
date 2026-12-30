package engine

import (
	"errors"
	"syscall"
)

// diskFull tells whether a write failed for lack of room: ERROR_HANDLE_DISK_FULL (39) or ERROR_DISK_FULL (112).
func diskFull(err error) bool {
	var errno syscall.Errno
	return errors.As(err, &errno) && (errno == 39 || errno == 112)
}
