package trial

import "time"

// SetTimes shortens what the tests would wait for.
func SetTimes(b, l, g time.Duration) (restore func()) {
	x, y, z := beat, liveEvery, grace
	beat, liveEvery, grace = b, l, g
	return func() { beat, liveEvery, grace = x, y, z }
}
