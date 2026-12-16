package stateport

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
)

// HoldRefusal is an audit-only observation, without a run mutation.
type HoldRefusal struct{ RunID, Step, Reason string }

func (q HoldRefusal) Valid() bool {
	return q.RunID != "" && ValidHoldRefusalReason(q.Reason) && utf8.ValidString(q.Step) && utf8.RuneCountInString(q.Step) <= 200 && strings.IndexFunc(q.Step, unicode.IsControl) < 0
}

// ValidHoldRefusalReason bounds the public reason retained in durable audits.
func ValidHoldRefusalReason(reason string) bool {
	return strings.TrimSpace(reason) != "" && publicerr.CheckMessage(reason, 40) == nil && strings.IndexFunc(reason, unicode.IsControl) < 0
}

// HoldAction carries a generation-bound action or metadata-only native offer.
// Action intent does not prove a command started or a release finished.
type HoldAction struct {
	Participant                       *model.HoldParticipant
	HeldSince                         time.Time
	TTLSeconds                        int64
	RunID, Step, Kind, NodeID, PodUID string
	FromStep                          string
	RefusalReason                     string
	Note                              string
	Category                          string
	FailedExit                        *int
	Revision                          int64
	Argv                              []string
	TimeoutS                          int
	Cycle                             *AssistCycleChange
}

func (q HoldAction) Valid() bool {
	if q.Participant != nil && !ValidHoldParticipant(*q.Participant) {
		return false
	}
	if q.RunID == "" || q.NodeID == "" || q.PodUID == "" || !q.validResumeLog() || !q.validFromStep() || !q.validRefusal() {
		return false
	}
	if q.Kind == "offer" {
		return q.validOffer()
	}
	return q.Kind == "cycle" && q.validCycleAction()
}

func (q HoldAction) validFromStep() bool {
	if q.FromStep == "" {
		return true
	}
	return q.Cycle != nil && (q.Cycle.Operation == "reserve" || q.Cycle.Operation == "resume") && utf8.ValidString(q.FromStep) && utf8.RuneCountInString(q.FromStep) <= 200 && strings.IndexFunc(q.FromStep, unicode.IsControl) < 0
}

// Offers reuse the indexed native identity in audits, without a cycle mutation.
func (q HoldAction) validOffer() bool {
	if q.Cycle == nil || q.Cycle.Operation != "offer" || len(q.Argv) != 0 || q.TimeoutS != 0 || q.RefusalReason != "" {
		return false
	}
	c := *q.Cycle
	switch c.Outcome {
	case "expired":
		c.Operation = "finish"
		return c.Valid()
	case "", "unknown":
		c.Operation, c.Outcome = "pickup", ""
		return c.Valid()
	}
	return false
}

func (q HoldAction) validRefusal() bool {
	if q.RefusalReason == "" {
		return true
	}
	return q.Cycle != nil && q.Cycle.Operation == "resume_refused" && ValidHoldRefusalReason(q.RefusalReason)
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
	Participant                        *model.HoldParticipant `json:",omitempty"`
	SupersededBy                       string                 `json:",omitempty"`
	HeldSince                          time.Time              `json:",omitzero"`
	TTLSeconds                         int64                  `json:",omitempty"`
	ID                                 int64                  `json:"-"`
	Actor                              string                 `json:"-"`
	Kind, Step, Reason, NodeID, PodUID string
	FromStep                           string `json:",omitempty"`
	RefusalReason                      string `json:",omitempty"`
	Note                               string `json:",omitempty"`
	Category                           string `json:",omitempty"`
	FailedExit                         *int   `json:",omitempty"`
	Argc                               int
	ArgvSHA256                         string
	Cycle                              *AssistCycleChange `json:",omitempty"`
}

func (q HoldAction) Audit(reason string) HoldAudit {
	raw, _ := json.Marshal(q.Argv)
	return HoldAudit{Participant: q.Participant, FromStep: q.FromStep, HeldSince: q.HeldSince, TTLSeconds: q.TTLSeconds, Kind: q.Kind, Step: q.Step, Reason: reason, RefusalReason: q.RefusalReason, Note: q.Note, Category: q.Category, FailedExit: q.FailedExit, NodeID: q.NodeID, PodUID: q.PodUID, Argc: len(q.Argv), ArgvSHA256: fmt.Sprintf("%x", sha256.Sum256(raw)), Cycle: q.Cycle}
}
