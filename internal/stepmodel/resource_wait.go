package stepmodel

import "time"

// ResourceWaitFact retains the Pod's creation time and effective spec request.
// CPU quantities are millicores; memory quantities are bytes. Allocatable is
// optional and describes an already observed node, never its free capacity.
type ResourceWaitFact struct {
	Since       time.Time `json:"since"`
	Resource    string    `json:"resource"`
	Request     int64     `json:"request"`
	Allocatable int64     `json:"allocatable,omitempty"`
}

// ResourceWait accepts only the two literal resource summaries.
func ResourceWait(reason string) bool {
	return reason == "not enough CPU on any node" || reason == "not enough memory on any node"
}
