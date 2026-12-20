package stepmodel

import "time"

const (
	NativeTimingHeading     = "Native timing:"
	IncompleteTimingHeading = "Native timing (observation coverage may be incomplete):"
)

// NativeTiming retains observations independently of execution or authority.
// Container endpoints describe lifetime; command endpoints require a receipt.
type NativeTiming struct {
	WorkflowUID string                 `json:"workflow_uid,omitempty"`
	Process     string                 `json:"process,omitempty"`
	Sequence    uint64                 `json:"sequence,omitempty"`
	Attempts    []NativeAttemptTiming  `json:"attempts,omitempty"`
	Causes      []NativeCauseInterval  `json:"causes,omitempty"`
	Sources     []NativeCoverage       `json:"sources,omitempty"`
	Gaps        []NativeObservationGap `json:"gaps,omitempty"`
	Omitted     NativeOmissions        `json:"omitted"`
	Incomplete  bool                   `json:"incomplete"`
	Cutoff      *time.Time             `json:"observed_cutoff,omitempty"`
}

type NativeAttemptTiming struct {
	Inconsistent       bool                    `json:"inconsistent,omitempty"`
	NodeID             string                  `json:"node_id,omitempty"`
	NodeName           string                  `json:"native_node_name,omitempty"`
	AssignedNode       string                  `json:"assigned_node,omitempty"`
	Evicted            bool                    `json:"evicted,omitempty"`
	EvictionResource   string                  `json:"eviction_resource,omitempty"`
	PodUID             string                  `json:"pod_uid,omitempty"`
	PodName            string                  `json:"pod_name,omitempty"`
	QueuedObserved     *time.Time              `json:"queued_observed,omitempty"`
	QueuedSource       string                  `json:"queued_source,omitempty"`
	PodCreated         *time.Time              `json:"pod_created,omitempty"`
	PodScheduled       *time.Time              `json:"pod_scheduled,omitempty"`
	ControllerStarted  *time.Time              `json:"controller_node_started,omitempty"`
	ControllerFinished *time.Time              `json:"controller_node_finished,omitempty"`
	Containers         []NativeContainerTiming `json:"containers,omitempty"`
}

// CPUUsage measures authored command executions in one container, including in-place resumes.
type CPUUsage struct {
	CPUSeconds  float64 `json:"cpu_seconds"`
	WallSeconds float64 `json:"wall_seconds"`
}

type NativeContainerTiming struct {
	CPU             *CPUUsage  `json:"cpu,omitempty"`
	Name            string     `json:"name"`
	Restart         int32      `json:"restart_count"`
	Started         *time.Time `json:"container_started,omitempty"`
	Finished        *time.Time `json:"container_finished,omitempty"`
	CommandStarted  *time.Time `json:"command_started,omitempty"`
	CommandFinished *time.Time `json:"command_finished,omitempty"`
	CommandSource   string     `json:"command_source,omitempty"`
	Inconsistent    bool       `json:"inconsistent,omitempty"`
}

type NativeCauseInterval struct {
	Inconsistent bool      `json:"inconsistent,omitempty"`
	NodeID       string    `json:"node_id,omitempty"`
	Container    string    `json:"container,omitempty"`
	Restart      int32     `json:"restart_count,omitempty"`
	Cause        string    `json:"cause"`
	PodUID       string    `json:"pod_uid,omitempty"`
	Source       string    `json:"source"`
	Epoch        uint64    `json:"epoch"`
	First        time.Time `json:"first_observed"`
	Last         time.Time `json:"last_observed"`
	Open         bool      `json:"open,omitempty"`
	Details      []string  `json:"detail_refs,omitempty"`
}

type NativeCoverage struct {
	Source      string     `json:"source"`
	Epoch       uint64     `json:"epoch"`
	Sequence    uint64     `json:"sequence"`
	LastTrusted *time.Time `json:"last_trusted,omitempty"`
	Healthy     bool       `json:"healthy"`
	Unknown     bool       `json:"unknown,omitempty"`
}

type NativeObservationGap struct {
	Source string     `json:"source"`
	From   *time.Time `json:"from,omitempty"`
	Until  *time.Time `json:"until,omitempty"`
}

type NativeOmissions struct {
	Keys       uint64 `json:"keys,omitempty"`
	Attempts   uint64 `json:"attempts,omitempty"`
	Containers uint64 `json:"containers,omitempty"`
	Causes     uint64 `json:"causes,omitempty"`
	Gaps       uint64 `json:"gaps,omitempty"`
	Details    uint64 `json:"details,omitempty"`
	Identities uint64 `json:"identities,omitempty"`
}
