package engine

import (
	"errors"
	"regexp"
	"strings"
)

var aboutCards = regexp.MustCompile(`(?i)metal|vulkan|cuda|device|offload|buffer size|backend|error|fail`)

// placement keeps, of the log of an engine that did not use its card well, the lines about cards: the log of a proof is deleted,
// and the reason of the refusal with it.
func placement(text string) error {
	var out []string
	for line := range strings.Lines(text) {
		if len(out) < 60 && aboutCards.MatchString(line) {
			out = append(out, strings.TrimSpace(line))
		}
	}
	return errors.New(strings.Join(out, "\n"))
}
