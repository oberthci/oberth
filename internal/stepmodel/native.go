package stepmodel

import (
	"strings"
	"time"
)

// Eviction resource values are bounded YAML names and quantities.
const (
	EvictionNamePattern  = `[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?`
	EvictionLimitPattern = `[0-9]{1,19}(?:\.[0-9]{1,9})?(?:[eE][+-]?[0-9]{1,3}|[numkMGTPE]|[KMGTPE]i)?`
)

// NativeDiagnostic carries typed observations, never authority to disclose the
// native message. Evidence is admin-only raw failure text, capped at 8 KiB.
// The service rebuilds scoped detail from the catalogue and typed failure facts.
type NativeDiagnostic struct {
	BoundVolumes          []BoundVolume     `json:"bound_volumes,omitempty"`
	VolumeCapacity        []VolumeCapacity  `json:"volume_capacity,omitempty"`
	FailureFacts          []FailureFact     `json:"failure_facts,omitempty"`
	Evidence              string            `json:"failure_evidence,omitempty"`
	HoldReportUnavailable bool              `json:"hold_report_unavailable,omitempty"`
	Cause                 string            `json:"cause,omitempty"`
	Source                string            `json:"source"`
	ResourceName          string            `json:"resource_name,omitempty"`
	ResourceLimit         string            `json:"resource_limit,omitempty"`
	Constraints           []string          `json:"constraints,omitempty"`
	ResourceWait          *ResourceWaitFact `json:"resource_wait,omitempty"`
	WorkflowUID           string            `json:"workflow_uid,omitempty"`
	NativeUID             string            `json:"native_uid,omitempty"`
	TransitionAt          *time.Time        `json:"transition_at,omitempty"`
}

// FailureFact contains no message or object name. Capture admits only objects
// related by UID to the run; the service allowlists kind and reason at disclosure.
type FailureFact struct {
	Kind     string    `json:"kind"`
	UID      string    `json:"uid,omitempty"`
	Reason   string    `json:"reason,omitempty"`
	Count    int32     `json:"count,omitempty"`
	FirstAt  time.Time `json:"first_at,omitzero"`
	LastAt   time.Time `json:"last_at,omitzero"`
	ExitCode *int32    `json:"exit_code,omitempty"`
}

// IsHoldEnding identifies the fixed facts that explain an ended hold.
func (f FailureFact) IsHoldEnding() bool {
	if f.Kind != "Hold" {
		return false
	}
	switch HoldEndOutcome(f.Reason) {
	case HoldCancelled, HoldExpired, HoldReleased:
		return true
	}
	return f.Reason == "interrupted" || HoldLossReason(f.Reason)
}

func (d *NativeDiagnostic) Clone() *NativeDiagnostic {
	if d == nil {
		return nil
	}
	copy := *d
	copy.BoundVolumes = append([]BoundVolume(nil), d.BoundVolumes...)
	for i := range copy.BoundVolumes {
		copy.BoundVolumes[i].Nodes = append([]string(nil), d.BoundVolumes[i].Nodes...)
	}
	copy.VolumeCapacity = append([]VolumeCapacity(nil), d.VolumeCapacity...)
	copy.FailureFacts = append([]FailureFact(nil), d.FailureFacts...)
	for i := range copy.FailureFacts {
		copy.FailureFacts[i].ExitCode = clonePointer(copy.FailureFacts[i].ExitCode)
	}
	copy.Constraints = append([]string(nil), d.Constraints...)
	copy.TransitionAt = clonePointer(d.TransitionAt)
	copy.ResourceWait = clonePointer(d.ResourceWait)
	return &copy
}

// NativeWait distinguishes a concrete current wait from a redundant status.
func NativeWait(reason string) bool {
	switch reason {
	case volumeBusyReason, volumeFullReason, volumeNodeReason, "waiting for a run slot", "waiting for a lock", "waiting for a node", "waiting for quota", "image pull failed", "starting containers", ReasonHeld:
		return true
	}
	return len(reason) <= 40 && (volumeReasonForm.MatchString(reason) || volumeResourceReasonForm.MatchString(reason)) || ResourceWait(reason) || strings.HasPrefix(reason, "waiting for sync limit ") || strings.HasPrefix(reason, "waiting for mutex ")
}

// HasAuthoredExit reports a recorded command exit, rather than a startup or
// delivery diagnosis. Container attribution still requires its native role.
func (s RunStep) HasAuthoredExit() bool {
	return s.FailureClass == FailureAuthor &&
		(s.DisplayReason == "out of memory" || strings.HasPrefix(s.DisplayReason, "exited with code "))
}

// HoldExpiryReason is the fixed vocabulary shared by receipts and readers.
func HoldExpiryReason(reason string) bool {
	switch reason {
	case "notice window", "assist window", "native deadline", "4h hold cap":
		return true
	}
	return false
}
