package stateport

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
)

// HoldAction is an audited intention tied to the selected native attempt.
// It is not a hold state or a receipt that a command started or a release finished.
type HoldAction struct {
	RunID, Step, Kind, NodeID, PodUID string
	Note                              string
	FailedExit                        *int
	Revision                          int64
	Argv                              []string
	TimeoutS                          int
	Cycle                             *AssistCycleChange
}

func (q HoldAction) Valid() bool {
	if q.RunID == "" || q.NodeID == "" || q.PodUID == "" || !q.validResumeLog() {
		return false
	}
	if q.Kind == "cycle" {
		return q.validCycleAction()
	}
	if q.Cycle != nil {
		return false
	}
	switch q.Kind {
	case "abandon":
		return len(q.Argv) == 0 && q.TimeoutS == 0
	default:
		return false
	}
}

func (q HoldAction) validResumeLog() bool {
	if q.Note == "" && q.FailedExit == nil {
		return true
	}
	if q.Cycle == nil || q.Cycle.Operation != "resume" || q.Note != AssistNote(q.Note) {
		return false
	}
	return q.FailedExit == nil || *q.FailedExit >= 0 && *q.FailedExit <= 255
}

func (q HoldAction) validCycleAction() bool {
	if q.Cycle == nil || !q.Cycle.Valid() {
		return false
	}
	if q.Cycle.Operation == "exec" {
		return validInspection(q)
	}
	return len(q.Argv) == 0 && q.TimeoutS == 0
}

func validInspection(q HoldAction) bool {
	return len(q.Argv) > 0 && len(q.Argv) <= 256 && q.Argv[0] != "" && q.TimeoutS > 0 && q.TimeoutS <= 900
}

// HoldAudit identifies an inspection without retaining command arguments.
type HoldAudit struct {
	Kind, Step, Reason, NodeID, PodUID string
	Note                               string `json:",omitempty"`
	FailedExit                         *int   `json:",omitempty"`
	Argc                               int
	ArgvSHA256                         string
	Cycle                              *AssistCycleChange `json:",omitempty"`
}

func (q HoldAction) Audit(reason string) HoldAudit {
	raw, _ := json.Marshal(q.Argv)
	return HoldAudit{Kind: q.Kind, Step: q.Step, Reason: reason, Note: q.Note, FailedExit: q.FailedExit, NodeID: q.NodeID, PodUID: q.PodUID, Argc: len(q.Argv), ArgvSHA256: fmt.Sprintf("%x", sha256.Sum256(raw)), Cycle: q.Cycle}
}
