package measure

import "github.com/Omniatek-fr/omnitalon/internal/choice"

// Exchanges are the typical exchanges of the needs.
var Exchanges = map[string]choice.Exchange{
	Chat:      {Read: 500, Write: 300},
	Documents: {Read: 12000, Write: 500},
	Code:      {Read: 6000, Write: 800},
	Tools:     {Read: 3000, Write: 150},
	Reason:    {Read: 500, Write: 1500},
}

// Seconds is the time of an exchange at these speeds. thinkTokens is what the model writes before an answer, on average.
// It is -1 when a speed is unknown.
func Seconds(e choice.Exchange, readTPS, writeTPS, thinkTokens float64) float64 {
	if readTPS <= 0 || writeTPS <= 0 {
		return -1
	}
	return float64(e.Read)/readTPS + (float64(e.Write)+max(thinkTokens, 0))/writeTPS
}
