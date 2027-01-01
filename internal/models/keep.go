package models

import "github.com/Omniatek-fr/omnitalon/internal/hardware"

// The memory left to the other programs, in MiB. It is taken from the memory of a dedicated card, and from the available memory
// of a Mac or of a PC without a card. KeepMiB is the only place that decides it: the plan, the trial, the engine and, by the
// line that was measured, the launch use its value.

const sharedMiB = 2048 // the least that a shared PC keeps, and what a dedicated card keeps whatever its size

// KeepRange is what the user may choose on a shared PC, in whole GiB. It depends on the size of the memory only, never on what is
// free now: the same choice gives the same amount from one day to the next.
type KeepRange struct{ Least, Advised, Most int }

// RangeOf gives the amounts of a PC. At most, half of the memory is kept.
func RangeOf(m hardware.Machine) KeepRange {
	r, total := KeepRange{sharedMiB, sharedMiB, 0}, m.RAMTotalMiB
	switch c := m.Best(); {
	case m.OS == "darwin": // also when the need leaves its card alone: the memory is the same, and so is the amount shown
		r.Advised = max(sharedMiB, wholeGiB(total/8))
	case c == nil:
		// A quarter, where a Mac keeps an eighth: the models that a processor runs fast enough are small, so the room costs
		// little, and an eighth would be less than what a PC always keeps for itself (ownMiB).
		r.Least = max(sharedMiB, (ownMiB(total)+1023)>>10<<10)
		r.Advised = max(r.Least, wholeGiB(total/4))
	default:
		total = c.TotalMiB
	}
	r.Most = max(r.Advised, wholeGiB(total/2))
	return r
}

// wholeGiB rounds to the nearest GiB, as a PC reports a little less than its size. A half goes down: 36 GB / 8 gives 4.
func wholeGiB(mib int) int { return max(mib+511, 0) >> 10 << 10 }

// KeepMiB is the amount for this PC. asked is the choice of the user on a shared PC, 0 for the advised one.
func KeepMiB(m hardware.Machine, shared bool, asked int) int {
	if shared {
		r := RangeOf(m)
		if asked <= 0 {
			return r.Advised
		}
		return min(max(asked, r.Least), r.Most)
	}
	switch c := m.Best(); {
	case c == nil:
		return ownMiB(m.RAMTotalMiB)
	case c.Kind == hardware.Unified:
		return 2 * macReserveMiB // a measure stops below the first one: the second one is for what the Mac does meanwhile
	}
	return cardReserveMiB
}

// FitTarget is the value of --fit-target that makes llama.cpp keep this amount. llama.cpp compares it with the free memory that
// the card reports, which is the right one on a dedicated card. Metal reports the limit that macOS gives to the card
// (recommendedMaxWorkingSetSize) and nothing of the other programs, so the target says how far under that limit the model must
// stay to leave keep of the available memory. Without a card, the processor only gets a warning from it: the plan does the work,
// and an integrated card that Vulkan uses keeps the usual reserve.
func FitTarget(m hardware.Machine, keep int) int {
	c := m.Best()
	switch {
	case c == nil:
		return cardReserveMiB
	case c.Kind != hardware.Unified || c.TotalMiB <= 0:
		return keep
	}
	room, _ := cardMiB(m, keep)
	return c.TotalMiB - room
}
