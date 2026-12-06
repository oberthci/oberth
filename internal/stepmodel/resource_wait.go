package stepmodel

import "time"

// ResourceWaitFact retains a never-started, unschedulable Pod's creation time
// and effective request for the limiting resource (or node placement).
// CPU quantities are millicores; memory quantities are bytes.
type ResourceWaitFact struct {
	Since    time.Time `json:"since"`
	Resource string    `json:"resource"`
	Request  int64     `json:"request"`
}

// ResourceWait accepts only the two literal resource summaries.
func ResourceWait(reason string) bool {
	return reason == "not enough CPU on any node" || reason == "not enough memory on any node"
}

// ResourceDeadline describes a deadline reached before Pod scheduling.
func ResourceDeadline(reason string) bool {
	return reason == "Timed out waiting for CPU" || reason == "Timed out waiting for memory" || reason == "Timed out waiting for a node"
}
