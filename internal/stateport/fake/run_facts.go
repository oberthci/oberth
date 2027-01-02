package fake

import (
	"context"
	"github.com/oberthci/oberth/internal/model"

	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func (m *runMemory) mutable(id string, revision int64) (stateport.Run, error) {
	r, ok := m.runs[id]
	if !ok {
		return r, runProblem(publicerr.NotFound)
	}
	if r.Revision != revision || runTerminal(r) {
		return r, runProblem(publicerr.Conflict)
	}
	return r.Clone(), nil
}

func (f *Runs) Finish(ctx context.Context, a stateport.Action, u stateport.RunUpdate) error {
	if err := fakeRunUpdate(u); err != nil {
		return err
	}
	return f.transact(ctx, a.Events, func(m *runMemory) error {
		if err := m.finishRun(ctx, a, u); err != nil {
			return err
		}
		return m.writeMissingRunFinished(m.runs[u.ID], a.Events)
	})
}

func (m *runMemory) finishRun(ctx context.Context, a stateport.Action, u stateport.RunUpdate) error {
	r, err := m.mutable(u.ID, u.Revision)
	if err != nil {
		return err
	}
	m.markAssistance(&r)
	if u.ProjectCI && (r.Origin.HasAssistance()) {
		return runProblem(publicerr.Conflict)
	}
	r.Status = u.Status
	outcome := "unknown"
	if u.Status == stepmodel.RunCancelled {
		if _, err := m.cancelHoldOffers(ctx, a, r, stateport.RunCancellation{ID: r.ID}); err != nil {
			return err
		}
		outcome = "canceled"
	}
	if err := m.closeAssistCycles(&r, outcome, m.now); err != nil {
		return err
	}
	finishRemainders(&r)
	r.Failure = u.Failure
	r.DisplayReason = u.Reason
	r.ScheduleSkipped = u.ScheduleSkipped
	if u.Restart {
		r.DisplayReason = stateport.ReasonRestart
	}
	r.Detail = u.Detail
	r.Diagnostic = u.Diagnostic.Clone()
	r.NativePhase = u.NativePhase
	r.Revision++
	r.FinishedAt = new(m.now)
	if u.Publication != nil {
		if err := m.publication(a, u.Publication.Publication, r); err != nil {
			return err
		}
	}
	m.runs[r.ID] = r.Clone()
	return nil
}

func (m *runMemory) markAssistance(r *stateport.Run) {
	if r.Origin.HasAssistance() {
		return
	}
	if r.Assistance.Count > 0 {
		r.Origin.Assisted = true
		r.Origin.AssistanceExclusion = r.Assistance.Cycles[0].Exclusion()
		return
	}
	for _, e := range m.events {
		if e.RunID == r.ID && e.Kind == string(model.EventRunHeld) {
			r.Origin.HoldExcluded = true
			r.Origin.AssistanceExclusion = model.HeldExclusion(e.Data)
			return
		}
	}
	r.Origin.AssistanceExclusion = stateport.ArmedStepExclusion(r.Admission.Plan, m.native[r.ID].Stored)
	r.Origin.HoldExcluded = r.Origin.AssistanceExclusion.Reason != ""
}

func (f *Runs) Cancel(ctx context.Context, a stateport.Action, u stateport.RunCancellation) (stateport.Obligation, error) {
	var result stateport.Obligation
	if a.Actor == "" {
		return result, runProblem(publicerr.InvalidInput)
	}
	err := f.transact(ctx, a.Events, func(m *runMemory) error {
		r, err := m.mutable(u.ID, u.Revision)
		if err != nil {
			return err
		}
		if u.SupersededBy != "" {
			next, ok := m.runs[u.SupersededBy]
			if !ok {
				return runProblem(publicerr.NotFound)
			}
			if err := stateport.CheckHoldSupersession(r, next); err != nil {
				return err
			}
		}
		old := m.obligations[u.ID+"\x00stop"]
		mode := "Stop"
		if u.Terminate || old.Revision > 0 {
			mode = "Terminate"
		}
		result = stateport.Obligation{RunID: u.ID, Kind: "stop", Value: mode, Actor: a.Actor, Revision: old.Revision + 1}
		count, err := m.cancelHoldOffers(ctx, a, r, u)
		if err != nil {
			return err
		}
		if err := m.closeAssistCycles(&r, "canceled", f.clock().UTC()); err != nil {
			return err
		}
		r.Revision++
		m.runs[r.ID] = r
		m.obligations[u.ID+"\x00stop"] = result
		m.appendAudit(model.AuditAction{Actor: a.Actor, Action: "run.cancel", ResourceType: "run", ResourceID: u.ID, Details: jsonValue(map[string]any{"reason": a.Reason, "obligation": result, "holds_open": count, "superseded_by": u.SupersededBy})})
		return nil
	})
	if err != nil {
		return stateport.Obligation{}, err
	}
	return result, nil
}

func (f *Runs) Obligations(ctx context.Context, id string) ([]stateport.Obligation, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	rows := []stateport.Obligation{}
	for _, o := range f.data.obligations {
		if o.RunID == id {
			rows = append(rows, o)
		}
	}
	return rows, nil
}

// AdvanceNative commits a native observation without changing the run-control revision.
func (f *Runs) AdvanceNative(ctx context.Context, id string) error {
	return f.transact(ctx, nil, func(m *runMemory) error {
		r, ok := m.runs[id]
		if !ok {
			return runProblem(publicerr.NotFound)
		}
		if !r.HasAdmission {
			return runProblem(publicerr.InvalidTransition)
		}
		r.EvidenceComplete = false
		m.runs[id] = r
		return nil
	}, stateport.Change{Run: id})
}

func fakeRunUpdate(u stateport.RunUpdate) error {
	if !u.Status.Valid() || u.Status == stepmodel.RunRunning || u.Status == stepmodel.RunQueued {
		return runProblem(publicerr.InvalidInput)
	}
	if !nativeVerdictValid(u) {
		return runProblem(publicerr.InvalidInput)
	}
	if u.Publication != nil && u.Publication.Publication.RunID != u.ID {
		return runProblem(publicerr.InvalidInput)
	}
	if u.Failure != nil && (!u.Failure.Class.Valid() || !u.Failure.Retry.Action.Valid()) {
		return runProblem(publicerr.InvalidInput)
	}
	return nil
}

func nativeVerdictValid(u stateport.RunUpdate) bool {
	return (u.Reason == "" || publicerr.CheckMessage(u.Reason, 40) == nil) && (u.NativePhase == nil || u.NativePhase.Valid())
}
