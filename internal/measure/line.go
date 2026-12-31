package measure

import (
	"fmt"
	"strings"
)

// These lines are for the log and for the diagnostic file. They never hold the text of a question nor of an answer.

func (s Step) Line() string {
	return strings.Join(strings.Fields(fmt.Sprintf("%s %s %s pass %d", s.Stage, s.Kind, s.Item, s.Pass)), " ")
}

func (c Config) Line() string {
	settings := "default settings"
	if len(c.Settings) > 0 {
		settings = strings.Join(c.Settings, " ")
	}
	line := fmt.Sprintf("%s, %s, context %d, %s", c.ModelID, c.Variant, c.Ctx, settings)
	if c.Think {
		line += ", thinking"
	}
	return line
}

func (l Loaded) Line() string {
	return fmt.Sprintf("loaded in %.1f s, %d of %d layers on the card, on the card: %v, weights by card (MiB): %v, card %d MiB used and %d free, memory %d MiB free, context %d of %d",
		l.LoadS, l.CardLayers, l.TotalLayers, l.OnCard, l.CardMiB, l.CardUsedMiB, l.CardFreeMiB, l.RAMFreeMiB, l.Ctx, l.CtxTrain)
}

func (r Reading) Line() string {
	line := fmt.Sprintf("%.1f s, first word %.2f s, read %d tokens at %.1f/s, wrote %d at %.1f/s", r.WallS, r.TTFTS, r.ReadTokens, r.ReadTPS, r.WriteTokens, r.WriteTPS)
	if r.ThinkTokens > 0 {
		line += fmt.Sprintf(", thought %d", r.ThinkTokens)
	}
	if r.State != "" {
		line += ", " + string(r.State)
	}
	if r.Partial != nil {
		line += fmt.Sprintf(" %.2f", *r.Partial)
	}
	if r.Cut {
		line += ", cut by the length limit"
	}
	if r.Fault != nil {
		line += ", fault " + r.Fault.Line()
	}
	return line
}
