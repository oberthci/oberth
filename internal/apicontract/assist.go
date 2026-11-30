package apicontract

import "time"

// AssistCycle exposes attributed metadata, never command arguments or streams.
type AssistCycle struct {
	Sequence    int64      `json:"sequence"`
	Step        string     `json:"step"`
	Actor       string     `json:"actor"`
	Generation  int64      `json:"hold_generation"`
	StartedAt   time.Time  `json:"started_at"`
	FinishedAt  *time.Time `json:"finished_at,omitempty"`
	Outcome     string     `json:"outcome"`
	Cause       string     `json:"cause,omitempty"`
	Exit        *int       `json:"exit,omitempty"`
	PatchSHA256 string     `json:"patch_sha256,omitempty"`
	PatchBytes  int64      `json:"patch_bytes"`
	PatchState  string     `json:"patch_state"`
}
