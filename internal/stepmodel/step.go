package stepmodel

import "time"

// StepStatus is pending, queued, running, held, passed, failed, skipped or unknown.
type StepStatus string

// ReasonHeld names a verified live hold in every public run and step projection.
const ReasonHeld = "held for a fix"

// ReasonWaitFailed identifies a failure to report the authored command's result.
const ReasonWaitFailed = "wait container failed to report result"

// The reasons of a run its held step ended (#2618), in the hold end's words.
const (
	ReasonHoldReleased  = "hold released"
	ReasonHoldExpired   = "hold expired"
	ReasonResumedFailed = "resumed step failed"
	ReasonHoldUnfixed   = "hold ended without a fix"
)

type StepAttempt struct {
	NodeID  string     `json:"node_id"`
	PodName string     `json:"pod_name"`
	Status  StepStatus `json:"status"`
	Attempt int        `json:"attempt,omitempty"`
}

type LogicalStepCounts struct {
	Total   int  `json:"step_count"`
	Exact   bool `json:"steps_planned_exact"`
	Pending int  `json:"pending"`
	Queued  int  `json:"queued"`
	Running int  `json:"running"` // Includes held containers, which still belong to the active run.
	Passed  int  `json:"passed"`
	Failed  int  `json:"failed"`
	Skipped int  `json:"skipped"`
	Unknown int  `json:"unknown"`
}

// FailureClass is unknown, author, infrastructure, deadline, cancelled or invariant.
type FailureClass string

type RetryHint struct {
	Action     RetryAction `json:"action"`
	ReasonCode string      `json:"reason_code"`
	Detail     string      `json:"detail,omitempty"`
	After      *time.Time  `json:"after,omitempty"`
}

type FailureRecord struct {
	Class  FailureClass `json:"failure_class"`
	Step   string       `json:"failed_step"`
	Name   string       `json:"failed_step_name"`
	NodeID string       `json:"node_id"`
	Retry  RetryHint    `json:"retry_hint"`
}
