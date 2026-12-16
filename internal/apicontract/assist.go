package apicontract

import (
	"github.com/oberthci/oberth/internal/model"
	"time"
)

// AssistCycle exposes attributed metadata, never command arguments or streams.
type AssistCycle struct {
	ResumedBy string     `json:"resumed_by,omitempty"`
	ResumedAt *time.Time `json:"resumed_at,omitempty"`
	ExecCount int        `json:"exec_count"`
	// RefusalCount includes history older than the latest 128 Refusals.
	RefusalCount int                 `json:"refusal_count,omitempty"`
	Refusals     []model.HoldRefusal `json:"refusals,omitempty"`
	Sequence     int64               `json:"sequence"`
	Step         string              `json:"step"`
	Actor        string              `json:"actor"`
	Generation   int64               `json:"hold_generation"`
	StartedAt    time.Time           `json:"started_at"`
	FinishedAt   *time.Time          `json:"finished_at,omitempty"`
	Outcome      string              `json:"outcome"`
	Cause        string              `json:"cause,omitempty"`
	Exit         *int                `json:"exit,omitempty"`
	PatchSHA256  string              `json:"patch_sha256,omitempty"`
	PatchBytes   int64               `json:"patch_bytes"`
	PatchState   string              `json:"patch_state"`
}
