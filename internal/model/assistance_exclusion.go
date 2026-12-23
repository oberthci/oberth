package model

import "encoding/json"

const (
	AssistanceHeld        = "held"
	AssistanceHoldExpired = "hold expired"
	AssistancePodReplaced = "pod replaced"
	AssistanceHoldUnknown = "hold state unknown"
	AssistanceResumed     = "resumed"
	AssistanceUnknownStep = "(unknown)"
)

// AssistanceExclusion is the frozen cause and native step at the evidence decision.
// An empty step names the root command; AssistanceUnknownStep marks lost history.
type AssistanceExclusion struct {
	Reason string `json:"reason"`
	Step   string `json:"step"`
	// StepName is populated only for live headers; Step keeps its existing meaning.
	StepName string `json:"step_name,omitempty"`
	// Cause is populated only for live headers: the stored eviction behind a replacement.
	Cause string `json:"cause,omitempty"`
}

// HeldExclusion records an observed hold, which alone proves no outcome.
func HeldExclusion(data json.RawMessage) AssistanceExclusion {
	var h struct {
		Step *string `json:"step"`
	}
	if json.Unmarshal(data, &h) != nil || h.Step == nil {
		return AssistanceExclusion{Reason: AssistanceHeld, Step: AssistanceUnknownStep}
	}
	return AssistanceExclusion{Reason: AssistanceHeld, Step: *h.Step}
}

// Exclusion uses the recorded outcome, never the reader's clock.
func (c AssistCycle) Exclusion() AssistanceExclusion {
	reason := AssistanceHeld
	if c.Outcome == "expired" {
		reason = AssistanceHoldExpired
	}
	return AssistanceExclusion{Reason: reason, Step: c.Step}
}
