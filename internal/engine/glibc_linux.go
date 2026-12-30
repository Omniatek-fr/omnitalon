package engine

import (
	"fmt"
	"os/exec"
	"strings"
)

func systemGlibc() (major, minor int, ok bool) {
	out, err := exec.Command("getconf", "GNU_LIBC_VERSION").Output()
	if err != nil {
		return 0, 0, false
	}
	var m, n int
	if _, err := fmt.Sscanf(strings.TrimSpace(string(out)), "glibc %d.%d", &m, &n); err != nil {
		return 0, 0, false
	}
	return m, n, true
}
