package stateport

import (
	"encoding/hex"
	"strings"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"github.com/oberthci/oberth/internal/stepmodel"
)

// AssistCycleChange is a generation-bound internal write, not a native command.
// Offer, pickup and reserve open uncounted cycles; exec and resume claim interventions.
type AssistCycleChange struct {
	Operation, NativeUID, Outcome string
	Generation                    int64
	Exit                          *int
	Cause                         string
	ExecSHA256                    string
	ExecID                        string `json:",omitempty"`
	BeforeDigest, AfterDigest     string
	Patch                         *model.AssistPatch
	PassedBeforePatch             []string `json:",omitempty"`
	PrePatchInFlight              []string `json:",omitempty"`
}

func (q AssistCycleChange) Valid() bool {
	if q.NativeUID == "" || q.Generation < 1 || !validAssistCause(q.Cause) {
		return false
	}
	if !q.validDetails() || !q.validExecIdentity() {
		return false
	}
	switch q.Operation {
	case "pickup", "reserve", "resume_refused", "exec", "resume", "observe", "abandon":
		return q.emptyDetails()
	case "checkpoint":
		return q.Outcome == "" && (q.Patch != nil || q.Cause != "" || q.Exit != nil)
	case "offer", "finish":
		return q.validTerminalDetails()
	}
	return false
}

func (q AssistCycleChange) validTerminalDetails() bool {
	if q.Operation == "finish" {
		return q.validOutcome()
	}
	switch q.Outcome {
	case "", "expired", "unknown":
		q.Outcome = ""
		return q.emptyDetails()
	}
	return false
}

// LeavesCycle makes native polling and repeated pickup idempotent, including
// receipt replay after the generation has already finished.
func (q AssistCycleChange) LeavesCycle(c model.AssistCycle) bool {
	switch q.Operation {
	case "pickup":
		return true
	case "offer":
		return c.FinishedAt != nil || q.Outcome == ""
	}
	return false
}

func (q AssistCycleChange) validExecIdentity() bool {
	if q.ExecID == "" {
		return true
	}
	switch q.Operation {
	case "exec", "checkpoint":
		return len(q.ExecID) <= 128
	}
	return false
}

func (q AssistCycleChange) validDetails() bool {
	if !q.validInvalidation() {
		return false
	}
	if q.Exit != nil && (*q.Exit < 0 || *q.Exit > 255) {
		return false
	}
	for _, digest := range []string{q.BeforeDigest, q.AfterDigest} {
		if digest != "" && !assistDigest(digest) {
			return false
		}
	}
	return (q.ExecSHA256 == "" || q.Operation == "checkpoint" && assistDigest(q.ExecSHA256)) && (q.Patch == nil || validAssistPatch(*q.Patch))
}

func (q AssistCycleChange) validInvalidation() bool {
	return len(q.PassedBeforePatch)+len(q.PrePatchInFlight) == 0 || q.Operation == "checkpoint" && q.Patch != nil && q.Patch.State == "sealed"
}

func (q AssistCycleChange) emptyDetails() bool {
	return q.Outcome == "" && q.Exit == nil && q.Cause == "" && q.Patch == nil && q.BeforeDigest == "" && q.AfterDigest == ""
}

func (q AssistCycleChange) validOutcome() bool {
	if q.Patch != nil || q.BeforeDigest != "" || q.AfterDigest != "" {
		return false
	}
	switch q.Outcome {
	case "passed":
		return q.Exit != nil && *q.Exit == 0
	case "failed":
		return q.Exit != nil && *q.Exit > 0
	case "abandoned", "expired", "canceled":
		return true
	case "unknown", "lost":
		return q.Exit == nil
	}
	return false
}

func assistDigest(value string) bool {
	decoded, err := hex.DecodeString(value)
	return err == nil && len(decoded) == 32 && value == strings.ToLower(value)
}

func validAssistPatch(p model.AssistPatch) bool {
	if p.Version != 0 || p.Size < 0 || p.Size > 4<<20 || len(p.Files) > 256 {
		return false
	}
	if p.State != "sealed" && p.State != "blocked" {
		return false
	}
	if p.Digest != "" && !assistDigest(p.Digest) || p.State == "sealed" && p.Digest == "" {
		return false
	}
	return validAssistFiles(p.Files)
}

func validAssistFiles(files []string) bool {
	seen := map[string]bool{}
	for _, file := range files {
		if sourcecontract.ValidateFilePath(file) != nil || strings.ContainsAny(file, "\\\x00\r\n") || seen[file] {
			return false
		}
		seen[file] = true
	}
	return true
}

func validAssistCause(cause string) bool {
	switch cause {
	case "", "exec_failed", "exec_timeout", "dispatch_unknown", "generation_advanced", "patch_blocked", "source_unavailable":
		return true
	}
	return false
}

// OpensCycle identifies the facts that can first record a held generation.
func (q AssistCycleChange) OpensCycle() bool {
	switch q.Operation {
	case "offer", "pickup", "reserve", "exec", "resume":
		return true
	}
	return false
}

// HoldOutcome records a release or a late offer without reopening a terminal run.
func (q AssistCycleChange) HoldOutcome(status stepmodel.RunStatus) string {
	switch q.Operation {
	case "offer":
		if q.Outcome == "" {
			switch status {
			case stepmodel.RunCancelled:
				return "canceled"
			case stepmodel.RunPassed, stepmodel.RunFailed:
				return "unknown"
			}
		}
		return q.Outcome
	case "abandon":
		return "abandoned"
	}
	return ""
}

// Operator keeps pickup attribution in audit and claims only the first exec/resume.
func (q AssistCycleChange) Operator(current, actor string) string {
	if current == "" && (q.Operation == "exec" || q.Operation == "resume") {
		return actor
	}
	return current
}
