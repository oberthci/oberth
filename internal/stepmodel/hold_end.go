package stepmodel

const (
	HoldOpened        = "opened"
	HoldReleased      = "released"
	HoldExpired       = "expired"
	HoldCancelled     = "cancelled"
	HoldResumed       = "resumed"
	HoldResumedPassed = HoldResumed + ", " + string(StepPassed)
	HoldResumedFailed = HoldResumed + ", " + string(StepFailed)
)

// HoldEndOutcome projects cycle outcomes, journal receipts and native facts
// onto the public vocabulary. Unobserved results stay unknown to the caller.
func HoldEndOutcome(outcome string) string {
	switch outcome {
	case HoldReleased, "abandoned", "hold released":
		return HoldReleased
	case HoldExpired, "hold expired":
		return HoldExpired
	case HoldCancelled, "canceled":
		return HoldCancelled
	case HoldResumed:
		return HoldResumed
	case string(StepPassed), HoldResumedPassed:
		return HoldResumedPassed
	case string(StepFailed), HoldResumedFailed:
		return HoldResumedFailed
	}
	if HoldExpiryReason(outcome) {
		return HoldExpired
	}
	return ""
}
