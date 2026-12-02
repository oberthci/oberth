package model

import (
	"encoding/json"
	"time"
)

const (
	AssistanceHeld        = "held"
	AssistanceHoldExpired = "hold expired"
	AssistancePodReplaced = "pod replaced"
	AssistanceHoldUnknown = "hold state unknown"
	AssistanceResumed     = "resumed"
)

// AssistanceExclusion is the frozen cause and native step at the evidence decision.
// An empty step names the root command.
type AssistanceExclusion struct {
	Reason string `json:"reason"`
	Step   string `json:"step"`
}

// HeldExclusion freezes whether the recorded hold deadline had elapsed at finish.
func HeldExclusion(data json.RawMessage, at time.Time) AssistanceExclusion {
	var h HeldNotice
	_ = json.Unmarshal(data, &h)
	reason := AssistanceHeld
	if !h.HeldSince.IsZero() && h.TTLSeconds > 0 && !at.Before(h.HeldSince.Add(time.Duration(h.TTLSeconds)*time.Second)) {
		reason = AssistanceHoldExpired
	}
	return AssistanceExclusion{Reason: reason, Step: h.Step}
}
