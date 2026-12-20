package stateport

import (
	"cmp"
	"context"
	"slices"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stepmodel"
)

// CancelHoldSnapshot retains only the latest generation per native identity.
// Add all candidate audits and cycles before applying identity-bound closing receipts.
type CancelHoldSnapshot struct {
	holds map[[3]string]cancelHold
}

type cancelHold struct {
	cycle          model.AssistCycle
	picked, closed bool
}

// AddAudit considers a release intent for the current native run even
// before the first offer arrives.
func (s *CancelHoldSnapshot) AddAudit(a HoldAudit, nativeUID string) {
	if a.Cycle == nil {
		return
	}
	if a.Kind != "offer" && (a.Cycle.Operation != "abandon" || a.Cycle.NativeUID != nativeUID) {
		return
	}
	s.add(model.AssistCycle{Step: a.Step, NodeID: a.NodeID, PodUID: a.PodUID, NativeUID: a.Cycle.NativeUID, Generation: a.Cycle.Generation, Outcome: a.Cycle.Outcome}, false)
}

func (s *CancelHoldSnapshot) AddCycle(c model.AssistCycle) { s.add(c, true) }

func (s *CancelHoldSnapshot) add(c model.AssistCycle, picked bool) {
	if s.holds == nil {
		s.holds = map[[3]string]cancelHold{}
	}
	key := [3]string{c.NodeID, c.PodUID, c.NativeUID}
	old, exists := s.holds[key]
	if exists && (old.cycle.Generation > c.Generation || old.cycle.Generation == c.Generation && !picked && (old.picked || HoldOfferRecorded(old.cycle.Outcome, c.Outcome))) {
		return
	}
	s.holds[key] = cancelHold{cycle: c, picked: picked}
}

func (s *CancelHoldSnapshot) Close(a HoldAudit) {
	if !a.ClosesHeldInterval() {
		return
	}
	key := [3]string{a.NodeID, a.PodUID, a.Cycle.NativeUID}
	h, exists := s.holds[key]
	if exists && h.cycle.Generation == a.Cycle.Generation {
		h.closed = true
		s.holds[key] = h
	}
}

// ClosesHeldInterval distinguishes closing receipts from inspection history.
// Resume dispatch ends the held interval. Release requires helper confirmation.
func (a HoldAudit) ClosesHeldInterval() bool {
	return a.Cycle != nil && (a.Cycle.Operation == "resume" || a.Cycle.Operation == "abandon_ack" || a.Kind == "offer" && a.Cycle.Outcome != "")
}

func (s *CancelHoldSnapshot) Holds(ctx context.Context) ([]HoldAudit, error) {
	out := []HoldAudit{}
	for _, h := range s.holds {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		c := h.cycle
		if h.closed || c.Outcome != "" && c.Outcome != "open" && c.Outcome != "abandoned" {
			continue
		}
		out = append(out, HoldAudit{Kind: "offer", Step: c.Step, NodeID: c.NodeID, PodUID: c.PodUID, Cycle: &AssistCycleChange{Operation: "offer", NativeUID: c.NativeUID, Generation: c.Generation, Outcome: "canceled"}})
	}
	slices.SortFunc(out, func(a, b HoldAudit) int {
		return cmp.Or(cmp.Compare(a.NodeID, b.NodeID), cmp.Compare(a.PodUID, b.PodUID), cmp.Compare(a.Cycle.NativeUID, b.Cycle.NativeUID), cmp.Compare(a.Cycle.Generation, b.Cycle.Generation))
	})
	return out, nil
}

func CancelHoldAction(runID string, h HoldAudit) HoldAction {
	return HoldAction{RunID: runID, Step: h.Step, NodeID: h.NodeID, PodUID: h.PodUID, Cycle: h.Cycle}
}

// CancelledHoldEvent journals the end alongside its generation-bound cancellation audit.
func CancelledHoldEvent(r Run, record model.HoldRecord, people []model.HoldParticipant, at time.Time) (EventWrite, error) {
	body, err := MarshalHoldEnd(model.HoldEnd{Outcome: stepmodel.HoldCancelled}, record, people, at)
	if err != nil {
		return EventWrite{}, err
	}
	return EventWrite{Dedupe: record.EndEventKey(), Event: model.AgentEvent{Kind: string(model.EventRunHoldEnded), At: at, Repo: r.Repo, RunID: r.ID, Ref: r.Ref, ObjectSHA: r.ObjectSHA, CommitSHA: r.CommitSHA, Summary: "hold " + stepmodel.HoldCancelled, Data: body}}, nil
}
