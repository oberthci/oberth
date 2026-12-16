package admissioncontract

import "time"

// DefaultHoldTTL and DefaultHoldNoticeTTL are the shipped assistance windows.
const DefaultHoldTTL = 30 * time.Minute
const DefaultHoldNoticeTTL = 5 * time.Minute

// MaxHoldTTL bounds configured holds and elapsed time from the first failure.
const MaxHoldTTL = 4 * time.Hour

// ValidHoldTTL checks the seconds used by server, chart and helper protocols.
func ValidHoldTTL(seconds int64) bool {
	return seconds >= 1 && seconds <= int64(MaxHoldTTL/time.Second)
}
