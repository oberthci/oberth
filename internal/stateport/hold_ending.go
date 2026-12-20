package stateport

import (
	"cmp"
	"encoding/json"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stepmodel"
)

// HoldEnding reconciles facts already scoped to one hold. A resume receipt
// closes the held interval. Only its command result can refine that ending.
func HoldEnding(cycle string, receipt model.HoldEnd, releaseAcknowledged bool) string {
	result := stepmodel.HoldEndOutcome(cycle)
	switch end := HoldReceiptOutcome(receipt); end {
	case stepmodel.HoldResumed:
		if result == stepmodel.HoldResumedPassed || result == stepmodel.HoldResumedFailed {
			return result
		}
		return end
	case "":
		if releaseAcknowledged {
			return stepmodel.HoldReleased
		}
		if result == stepmodel.HoldReleased {
			return ""
		}
		return result
	default:
		return end
	}
}

// PendingResume names a hold between its resume and the result. Nothing ended yet.
func PendingResume(c model.AssistCycle, dispatched bool) string {
	if dispatched && c.Outcome == "open" {
		return stepmodel.HoldResumed
	}
	return ""
}

// HoldEndMatches checks the native binding and the full held step identity.
func HoldEndMatches(c model.AssistCycle, end model.HoldEnd, nativeUID string) bool {
	return c.NativeUID == nativeUID && c.Step == end.Step && c.NodeID == end.NodeID && c.PodUID == end.PodUID && c.Generation == end.Generation
}

type holdEndReceipts struct {
	nativeUID        string
	ends             map[statsCycleKey]model.HoldEnd
	acknowledgements map[statsCycleKey]bool
	dispatches       map[statsCycleKey]resumeDispatch
}

type resumeDispatch struct {
	id         int64
	dispatched bool
}

func (f AssistStatsRun) holdEndReceipts() holdEndReceipts {
	receipts := holdEndReceipts{nativeUID: f.Run.Origin.NativeUID(), ends: make(map[statsCycleKey]model.HoldEnd, len(f.HoldEnds)), acknowledgements: map[statsCycleKey]bool{}, dispatches: map[statsCycleKey]resumeDispatch{}}
	for _, end := range f.HoldEnds {
		if end.RunID == f.Run.ID {
			receipts.ends[statsCycleKey{end.NodeID, end.PodUID, receipts.nativeUID, end.Generation}] = end
		}
	}
	for _, a := range f.Audits {
		if a.Cycle != nil && a.RefusalReason == "" && a.Cycle.Operation == "abandon_ack" {
			receipts.acknowledgements[a.key()] = true
		}
		// The audit query promises no order.
		if dispatched, decides := a.resumeDispatch(); decides && a.ID >= receipts.dispatches[a.key()].id {
			receipts.dispatches[a.key()] = resumeDispatch{id: a.ID, dispatched: dispatched}
		}
	}
	return receipts
}

func (r holdEndReceipts) matchingEnd(c model.AssistCycle) model.HoldEnd {
	end := r.ends[statsKey(c)]
	if HoldEndMatches(c, end, r.nativeUID) {
		return end
	}
	return model.HoldEnd{}
}

func (r holdEndReceipts) outcome(c model.AssistCycle) string {
	key := statsKey(c)
	return cmp.Or(HoldEnding(c.Outcome, r.matchingEnd(c), r.acknowledgements[key]), PendingResume(c, r.dispatches[key].dispatched))
}

// counted is the statistics' outcome: a resumed hold stays resumed when its
// rerun was lost, expired or cancelled. Only a command result refines it.
func (r holdEndReceipts) counted(c model.AssistCycle) string {
	outcome := r.outcome(c)
	switch outcome {
	case stepmodel.HoldExpired, stepmodel.HoldCancelled, string(stepmodel.StepFailed):
		if r.dispatches[statsKey(c)].dispatched {
			return stepmodel.HoldResumed
		}
	}
	return outcome
}

// MarshalHoldEnd keeps the newest refusal details that fit the event. The
// exact count and the full generation audit survive trimming of the payload.
func MarshalHoldEnd(end model.HoldEnd, record model.HoldRecord, people []model.HoldParticipant, at time.Time) ([]byte, error) {
	end.HeldNotice, end.At, end.Participants = record.HeldNotice, at, people
	for i := range people {
		people[i].Session = ""
	}
	end.Refusals, end.RefusalCount = record.Refusals, record.RefusalCount
	if record.SecondsAfterOpen > 0 {
		end.SecondsAfterOpen = new(record.SecondsAfterOpen)
	}
	for {
		body, err := json.Marshal(end)
		if err != nil || len(body) <= model.MaxEventDataBytes || len(end.Refusals) == 0 && len(end.Participants) == 0 {
			return body, err
		}
		if len(end.Refusals) > 0 {
			end.Refusals = end.Refusals[1:]
		} else {
			end.Participants = end.Participants[:len(end.Participants)-1]
		}
	}
}

// RunHoldEnd ends a resumed hold together with its run, before a result came.
// A cancellation ends any open hold. Otherwise only a dispatched resume did.
func RunHoldEnd(r Run, end model.HoldEnd, record model.HoldRecord) (EventWrite, bool, error) {
	cancelled := end.Outcome == "canceled"
	end.Outcome = stepmodel.HoldResumed
	if cancelled {
		end.Outcome = stepmodel.HoldCancelled
	}
	if record.ResumedAt == nil || !cancelled && !record.Dispatched {
		return EventWrite{}, false, nil
	}
	event, err := HoldEndEvent(r, end, record)
	return event, err == nil, err
}

// HoldEndEvent journals an end whose time and participants the caller has set.
func HoldEndEvent(r Run, end model.HoldEnd, record model.HoldRecord) (EventWrite, error) {
	body, err := MarshalHoldEnd(end, record, end.Participants, end.At)
	if err != nil {
		return EventWrite{}, err
	}
	return EventWrite{Dedupe: record.EndEventKey(), Event: model.AgentEvent{Kind: string(model.EventRunHoldEnded), At: end.At, Repo: r.Repo, RunID: r.ID, Ref: r.Ref, ObjectSHA: r.ObjectSHA, CommitSHA: r.CommitSHA, Summary: "hold " + HoldReceiptOutcome(end), Data: body}}, nil
}
