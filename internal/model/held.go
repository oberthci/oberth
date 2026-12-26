package model

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"github.com/oberthci/oberth/internal/stepmodel"
	"strconv"
	"time"
)

const (
	MaxHoldStdin                  = 64 << 10
	HoldReleasePendingReason      = "hold release pending"
	HoldReleasedReason            = "hold already released"
	HoldClosedReason              = "hold cycle closed"
	HoldResumeRecordedReason      = "resume recorded"
	HoldAvailabilityUnknownReason = "availability unknown"
	HoldGoneRemedy                = "List holds; if none remain, read the run status."
	HoldRetryRemedy               = "List holds, then retry with the current pod UID and generation."
	HoldAbandonRemedy             = "Abandon the hold; this run cannot resume in place."
)

// HeldNotice describes one observed hold entry. It carries no outcome or live countdown.
type HeldNotice struct {
	Generation       int64               `json:"hold_generation"`
	RunID            string              `json:"run_id"`
	Step             string              `json:"step"`
	NodeID           string              `json:"node_id"`
	PodUID           string              `json:"pod_uid"`
	OfferedAt        time.Time           `json:"offered_at,omitzero"`
	HeldSince        time.Time           `json:"held_since,omitzero"`
	OpenBy           time.Time           `json:"open_by,omitzero"`
	SecondsAfterOpen int64               `json:"seconds_after_open"`
	PatchOnly        bool                `json:"patch_only"`
	FirstCommand     *stepmodel.NextStep `json:"first_command,omitempty"`
	RepairRoute      string              `json:"repair_route,omitempty"`
	Guidance         string              `json:"guidance,omitempty"`
	HoldDeadline     time.Time           `json:"hold_deadline,omitzero"`
	// Actionable and Reason are the hold's availability. In an offered notice
	// (LiveHold.Notice) Reason is set only when the server refuses to repair the
	// hold in place, and names why in server words, never authored text.
	Actionable bool   `json:"actionable"`
	Reason     string `json:"reason,omitempty"`
}

// HoldSecretStepReason is a repair refusal when a secret route requires push authority.
const HoldSecretStepReason = "secret step follows"

// HoldDeadlineReason is the notice reason when the native deadline blocks repair.
const HoldDeadlineReason = "native deadline too soon"

// Blocked reports an offered hold the server refuses to repair; Reason names why.
func (h HeldNotice) Blocked() bool { return !h.Actionable && h.Reason != "" }

// FixedBlockReason projects fixed reasons from hold event data, including stored notices.
func (h HeldNotice) FixedBlockReason() string {
	if h.Blocked() {
		switch h.Reason {
		case HoldSecretStepReason, HoldDeadlineReason, HoldResumeRecordedReason, HoldAvailabilityUnknownReason:
			return h.Reason
		}
	}
	return ""
}

// Identity is the durable event key for this exact held step and attempt.
func (h HeldNotice) Identity() string {
	identity, _ := json.Marshal([]string{h.RunID, h.Step, h.NodeID, h.PodUID, strconv.FormatInt(h.Generation, 10)})
	return fmt.Sprintf("%x", sha256.Sum256(identity))
}

// EndEventKey shares one durable journal entry for the end of each hold.
func (h HeldNotice) EndEventKey() string {
	return string(EventRunHoldEnded) + ":" + h.RunID + ":hold-end:" + h.Identity()
}

// ContinuationKey identifies the exact helper entry across blocking wait requests.
func (h HeldNotice) ContinuationKey() string {
	return h.NodeID + ":" + h.PodUID + ":" + strconv.FormatInt(h.Generation, 10)
}

// LiveHold is an observed status reply from the helper.
// Actionable describes resume readiness; Remedy can offer inspection while waiting.
type LiveHold struct {
	HeldNotice
	// RefusalCount includes history older than the latest 128 Refusals.
	RefusalCount int               `json:"refusal_count,omitempty"`
	Refusals     []HoldRefusal     `json:"refusals,omitempty"`
	HoldReason   string            `json:"hold_reason,omitempty"`
	Participants []HoldParticipant `json:"participants,omitempty"`
	End          time.Time         `json:"end,omitzero"`
	// RestartCycle and NativeUID bind a replacement to its accepted upstream retry.
	RestartCycle        int64        `json:"-"`
	NativeUID           string       `json:"-"`
	RestartCount        int32        `json:"-"`
	CommandDurationMS   int64        `json:"-"`
	OriginalExit        int          `json:"-"`
	LastExit            *int         `json:"-"` // The settled command exit retained for a native hold loss.
	State               string       `json:"-"`
	LossCause           string       `json:"-"`
	ReadinessError      error        `json:"-"`
	Results             []HoldResult `json:"-"`
	PodName             string       `json:"pod_name"`
	ClockReason         string       `json:"clock_reason,omitempty"`
	RemainingSeconds    int64        `json:"remaining_seconds"`
	RemainingMS         int64        `json:"remaining_ms,omitempty"`
	OpenedMS            int64        `json:"-"` // What an open grants; RemainingMS once opened.
	AvailabilityUnknown bool         `json:"availability_unknown,omitempty"`
	Detail              string       `json:"detail,omitempty"`
	Remedy              string       `json:"remedy,omitempty"`
	TTLPaused           bool         `json:"ttl_paused,omitempty"`

	FromSteps []string        `json:"from_steps,omitempty"` // Live hold list only, never persisted in a notice.
	RerunFrom map[string]bool `json:"-"`                    // Passed steps the dispatch planner accepts for this hold.
}

// BoundTo identifies a verified helper reply for this run, independent of resume readiness.
func (h LiveHold) BoundTo(run string) bool {
	return h.RunID == run && !h.AvailabilityUnknown && h.Generation > 0 && h.PodUID != "" && h.NodeID != "" && h.PodName != ""
}

// ResumePending identifies passing refusals that can recover without a new hold.
func (h LiveHold) ResumePending() bool {
	return !h.Actionable && (h.Reason == "run is still finishing" || h.Reason == "starting")
}

// ResumeRecorded identifies a listed hold whose resume still runs; waits skip it.
func (h LiveHold) ResumeRecorded() bool {
	return !h.Actionable && h.Reason == HoldResumeRecordedReason
}

// Notice is the hold as offered to agents. A hold that only waits to settle is
// offered as actionable; any other refusal arrives with its fixed reason.
func (h LiveHold) Notice() HeldNotice {
	n := h.HeldNotice
	if n.Actionable || h.ResumePending() {
		n.Actionable, n.Reason = true, ""
	}
	return n
}

// MarshalJSON keeps the configured window and live countdown distinct.
func (h LiveHold) MarshalJSON() ([]byte, error) {
	type liveHold LiveHold
	h.RemainingSeconds = (max(0, h.RemainingMS) + 999) / 1000
	return json.Marshal(liveHold(h))
}

// UnmarshalJSON restores the configured TTL and precise millisecond countdown.
func (h *LiveHold) UnmarshalJSON(body []byte) error {
	type liveHold LiveHold
	var decoded liveHold
	if err := json.Unmarshal(body, &decoded); err != nil {
		return err
	}
	*h = LiveHold(decoded)
	return nil
}

// HoldResult is the helper's receipt for one explicit authored-command rerun.
type HoldResult struct {
	Generation  int64  `json:"generation"`
	OperationID string `json:"operation_id"`
	Outcome     string `json:"outcome"`
	ExitCode    int    `json:"exit_code"`
}

// UnarmedStep is an admission decision, without a live Pod or hold authority.
type UnarmedStep struct {
	Step   string `json:"step"`
	Name   string `json:"name"`
	Reason string `json:"reason"`
}

// HoldRepairRoute describes the supported input after a verified helper reply.
func (h HeldNotice) HoldRepairRoute() string {
	if h.Generation < 1 {
		return ""
	}
	if h.PatchOnly {
		return "patch-only: resume with a patch; edits under .oberth/ cannot be resumed"
	}
	return "exec, then resume; edits under .oberth/ cannot be resumed"
}
