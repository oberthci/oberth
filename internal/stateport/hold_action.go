package stateport

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"github.com/oberthci/oberth/internal/publicerr"
)

// HoldRefusal is an audit-only observation, without a run mutation.
type HoldRefusal struct{ RunID, Step, Reason string }

// HoldAction is an audited intention tied to the selected native attempt.
// It is not a hold state or a receipt that a command started or a release finished.
type HoldAction struct {
	RunID, Step, Kind, NodeID, PodUID string
	RefusalReason                     string
	Note                              string
	FailedExit                        *int
	Revision                          int64
	Argv                              []string
	TimeoutS                          int
	Cycle                             *AssistCycleChange
}

func (q HoldAction) Valid() bool {
	if q.RunID == "" || q.NodeID == "" || q.PodUID == "" || !q.validResumeLog() || !q.validRefusal() {
		return false
	}
	return q.Kind == "cycle" && q.validCycleAction()
}

func (q HoldAction) validRefusal() bool {
	if q.RefusalReason == "" {
		return true
	}
	return q.Cycle != nil && q.Cycle.Operation == "resume_refused" && publicerr.CheckMessage(q.RefusalReason, 80) == nil
}

func (q HoldAction) validResumeLog() bool {
	if q.Note == "" && q.FailedExit == nil {
		return true
	}
	if q.Cycle == nil || (q.Cycle.Operation != "resume" && q.Cycle.Operation != "reserve") || q.Note != AssistNote(q.Note) {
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
	ID                                 int64  `json:"-"`
	Actor                              string `json:"-"`
	Kind, Step, Reason, NodeID, PodUID string
	RefusalReason                      string `json:",omitempty"`
	Note                               string `json:",omitempty"`
	FailedExit                         *int   `json:",omitempty"`
	Argc                               int
	ArgvSHA256                         string
	Cycle                              *AssistCycleChange `json:",omitempty"`
}

func (q HoldAction) Audit(reason string) HoldAudit {
	raw, _ := json.Marshal(q.Argv)
	return HoldAudit{Kind: q.Kind, Step: q.Step, Reason: reason, RefusalReason: q.RefusalReason, Note: q.Note, FailedExit: q.FailedExit, NodeID: q.NodeID, PodUID: q.PodUID, Argc: len(q.Argv), ArgvSHA256: fmt.Sprintf("%x", sha256.Sum256(raw)), Cycle: q.Cycle}
}
