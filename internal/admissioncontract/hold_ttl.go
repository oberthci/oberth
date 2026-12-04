package admissioncontract

import "time"

// MaxHoldTTL bounds configured holds and elapsed time from the first failure.
const MaxHoldTTL = 4 * time.Hour

// ValidHoldTTL checks the seconds used by server, chart and helper protocols.
func ValidHoldTTL(seconds int64) bool {
	return seconds >= 1 && seconds <= int64(MaxHoldTTL/time.Second)
}
