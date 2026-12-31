package engine

import (
	"errors"
	"regexp"
	"slices"
	"strings"
)

var aboutCards = regexp.MustCompile(`(?i)metal|vulkan|cuda|device|offload|buffer size|backend|error|fail|assert`)

// placement keeps, of the log of an engine that did not pass its proof, the lines about cards and those of a crash: this log is
// deleted, and the reason of the refusal with it.
func placement(text string) error {
	var out []string
	for line := range strings.Lines(text) {
		if aboutCards.MatchString(line) {
			out = append(out, strings.TrimSpace(line))
		}
	}
	if len(out) > 60 {
		out = slices.Concat(out[:40], []string{"(...)"}, out[len(out)-20:])
	}
	return errors.New(strings.Join(out, "\n"))
}
