package stepmodel

import "strings"

const (
	HoldLossOOM      = "hold lost: out of memory"
	HoldLossPodGone  = "hold lost: pod gone"
	HoldLossEvicted  = "hold lost: pod evicted"
	HoldLossNodeGone = "hold lost: node gone"
	HoldLossKilled   = "hold lost: container killed"
)

func HoldLossReason(reason string) bool {
	switch reason {
	case HoldLossOOM, HoldLossPodGone, HoldLossEvicted, HoldLossNodeGone, HoldLossKilled:
		return true
	}
	return false
}

// HoldLossDetail is the cause without the receipt's outcome prefix.
func HoldLossDetail(reason string) string {
	return strings.TrimPrefix(reason, "hold lost: ")
}
