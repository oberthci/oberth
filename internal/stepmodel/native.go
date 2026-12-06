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
// native message. The service rebuilds public detail from this finite catalogue.
type NativeDiagnostic struct {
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
	WaitSeconds           *int64            `json:"wait_seconds,omitempty"`
	CPURequest            string            `json:"cpu_request,omitempty"`
	MemoryRequest         string            `json:"memory_request,omitempty"`
}

func (d *NativeDiagnostic) Clone() *NativeDiagnostic {
	if d == nil {
		return nil
	}
	copy := *d
	copy.Constraints = append([]string(nil), d.Constraints...)
	copy.TransitionAt = clonePointer(d.TransitionAt)
	copy.ResourceWait = clonePointer(d.ResourceWait)
	copy.WaitSeconds = clonePointer(d.WaitSeconds)
	return &copy
}

// NativeWait distinguishes a concrete current wait from a redundant status.
func NativeWait(reason string) bool {
	switch reason {
	case "waiting for a run slot", "waiting for a lock", "waiting for a node", "waiting for quota", "image pull failed", "starting containers", "held for debugging":
		return true
	}
	return ResourceWait(reason) || strings.HasPrefix(reason, "waiting for sync limit ") || strings.HasPrefix(reason, "waiting for mutex ")
}

// HasAuthoredExit reports a recorded command exit, rather than a startup or
// delivery diagnosis. Container attribution still requires its native role.
func (s RunStep) HasAuthoredExit() bool {
	return s.FailureClass == FailureAuthor &&
		(s.DisplayReason == "out of memory" || strings.HasPrefix(s.DisplayReason, "exited with code "))
}
