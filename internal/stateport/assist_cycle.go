package stateport

import (
	"encoding/hex"
	"strings"

	"github.com/oberthci/oberth/internal/gitoid"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"github.com/oberthci/oberth/internal/stepmodel"
)

// CheckAssistCycleOpen shares action readiness with live hold readers.
func CheckAssistCycleOpen(c model.AssistCycle) error {
	if c.FinishedAt != nil || c.Outcome != "open" {
		return publicerr.New(publicerr.Conflict, model.HoldClosedReason, model.HoldGoneRemedy, nil)
	}
	return nil
}

// NeedsAssistPickup reports whether an open cycle still lacks its first actor.
func NeedsAssistPickup(c model.AssistCycle) bool {
	return c.Actor == "" && CheckAssistCycleOpen(c) == nil
}

// AssistCycleChange is a generation-bound internal write, not a native command.
// Pickup, exec and resume attribute cycles; reserve alone leaves them unclaimed.
type AssistCycleChange struct {
	Operation, NativeUID, Outcome string
	Generation                    int64
	RestartCount                  int32 `json:",omitempty"`
	Exit                          *int
	Cause                         string
	ExecSHA256                    string
	ExecID                        string `json:",omitempty"`
	BeforeDigest, AfterDigest     string
	FixSHA                        string `json:",omitempty"`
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
	if q.FixSHA != "" {
		return q.validFix()
	}
	return q.validOperation()
}

func (q AssistCycleChange) validOperation() bool {
	switch q.Operation {
	case "claim", "pickup", "reserve", "resume_refused", "exec", "resume", "abandon", "abandon_ack":
		return q.emptyDetails()
	case "observe":
		if q.Cause == "dispatch_unknown" {
			q.Cause = ""
		}
		return q.emptyDetails()
	case "checkpoint":
		return q.Outcome == "" && (q.Patch != nil || q.Cause != "" || q.Exit != nil)
	case "finish":
		return q.validOutcome()
	}
	return false
}

func (q AssistCycleChange) validFix() bool {
	return q.Operation == "resume" && gitoid.Valid(q.FixSHA) &&
		q.Patch != nil && q.Patch.State == "sealed" && q.BeforeDigest != "" && q.AfterDigest != "" &&
		q.Outcome == "" && q.Exit == nil && q.Cause == ""
}

// ReplacesFix reports a change to a recorded commit fix, or a commit fix on a
// cycle that already sealed another patch. Neither may be recorded.
func (q AssistCycleChange) ReplacesFix(c model.AssistCycle) bool {
	return c.FixSHA != "" && (q.Operation == "resume" || q.Patch != nil) || q.FixSHA != "" && c.Patch.State == "sealed"
}

// RepeatsFix reports the recorded commit dispatch of an open cycle. The store
// checks it like the first one and writes nothing.
func (q AssistCycleChange) RepeatsFix(c model.AssistCycle) bool {
	return q.FixSHA != "" && q.FixSHA == c.FixSHA && q.BeforeDigest == c.BeforeDigest && q.AfterDigest == c.AfterDigest && CheckAssistCycleOpen(c) == nil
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
	return len(q.PassedBeforePatch)+len(q.PrePatchInFlight) == 0 || (q.Operation == "checkpoint" || q.FixSHA != "") && q.Patch != nil && q.Patch.State == "sealed"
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
	if stepmodel.HoldExpiryReason(cause) {
		return true
	}
	switch cause {
	case "", "exec_failed", "exec_timeout", "dispatch_unknown", "generation_advanced", "patch_blocked", "source_unavailable":
		return true
	}
	return false
}

// OpensCycle identifies the facts that can first record a held generation.
func (q AssistCycleChange) OpensCycle() bool {
	switch q.Operation {
	case "claim", "pickup", "reserve", "exec", "resume":
		return true
	}
	return false
}

// HoldOutcome records an explicit release without a rerun.
func (q AssistCycleChange) HoldOutcome() string {
	switch q.Operation {
	case "abandon":
		return "abandoned"
	}
	return ""
}

// Operator attributes a cycle to its first pickup, exec or resume.
func (q AssistCycleChange) Operator(current, actor string) string {
	if current == "" && (q.Operation == "claim" || q.Operation == "pickup" || q.Operation == "exec" || q.Operation == "resume") {
		return actor
	}
	return current
}
