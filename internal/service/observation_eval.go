package service

import (
	"context"
	"reflect"
	"slices"
	"time"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func (s *Service) evaluateObservation(ctx context.Context, a actor.Actor, v *stateport.ObservationRecord, state *observationState) (any, bool, error) {
	switch v.Tool {
	case "events_wait":
		return s.evaluateEventObservation(ctx, a, v, state)
	case "promote_status":
		return s.evaluatePromotionObservation(ctx, v)
	default:
		return s.evaluateRunObservation(ctx, a, v, state)
	}
}

func (s *Service) evaluateRunObservation(ctx context.Context, a actor.Actor, v *stateport.ObservationRecord, state *observationState) (any, bool, error) {
	if v.Target == "" && state.CommitSHA != "" {
		r, err := s.commitRun(ctx, a, runQuery{Repo: v.Repo, SHA: state.CommitSHA, Trigger: state.CommitTrigger, Action: v.Tool})
		if missingCommitRun(err) {
			return apicontract.WaitResult{CommitSHA: state.CommitSHA, TimedOut: !s.c.Now().Before(v.Deadline)}, !s.c.Now().Before(v.Deadline), nil
		}
		if err != nil {
			return nil, false, err
		}
		v.Target = r.ID
	}
	r, err := s.c.Runs.Run(ctx, v.Target)
	if err != nil {
		return nil, false, err
	}
	view, err := s.view(ctx, a, r)
	if err != nil {
		return nil, false, err
	}
	out := apicontract.WaitResult{Run: &view, UnarmedSteps: unarmedSteps(r)}
	if state.Until == "held" {
		return s.evaluateHoldObservation(ctx, holdEvaluation{Record: v, State: state, Run: r, Result: out})
	}
	if state.Until == "any" {
		return s.evaluateAnyObservation(ctx, holdEvaluation{Record: v, State: state, Run: r, Result: out})
	}
	if terminal(r.Status) {
		terminalObservation(&out, r, v.Deadline)
		return out, true, nil
	}
	out.TimedOut = !s.c.Now().Before(v.Deadline)
	return out, out.TimedOut, nil
}

func terminalObservation(out *apicontract.WaitResult, r stateport.Run, deadline time.Time) {
	if r.FinishedAt == nil || r.FinishedAt.IsZero() {
		out.SnapshotNeeded = true
		return
	}
	out.TimedOut = r.FinishedAt.After(deadline)
}

func (s *Service) evaluateAnyObservation(ctx context.Context, e holdEvaluation) (any, bool, error) {
	v, state := e.Record, e.State
	current, err := observationBaseline(e.Run)
	if err != nil {
		return nil, false, err
	}
	live, _, unknown := s.observedLiveHolds(ctx, e.Run, true)
	changed := current != state.Baseline || !sameAnyHolds(live, state.Saved)
	if changed && !unknown && !s.c.Now().After(v.Deadline) {
		return e.Result, true, nil
	}
	page, err := s.c.Events.Events(ctx, stateport.EventFilter{Repositories: []string{v.Repo}, RunIDs: []string{v.Target}, After: state.Cursor, Limit: 500})
	if err != nil {
		return nil, false, err
	}
	if timelyObservationEvent(page, v.Deadline) {
		return e.Result, true, nil
	}
	if page.Gap || page.HasMore {
		e.Result.SnapshotNeeded = true
		return e.Result, true, nil
	}
	state.Cursor = page.NextAfterID
	return anyObservationDeadline(e.Result, changed, unknown, !s.c.Now().Before(v.Deadline))
}

func anyObservationDeadline(out apicontract.WaitResult, changed, unknown, expired bool) (any, bool, error) {
	out.SnapshotNeeded = (changed || unknown) && expired
	out.TimedOut = expired && !out.SnapshotNeeded
	return out, expired, nil
}

func timelyObservationEvent(page model.EventPage, deadline time.Time) bool {
	for _, event := range page.Events {
		if !event.At.IsZero() && !event.At.After(deadline) {
			return true
		}
	}
	return false
}

func (s *Service) evaluateEventObservation(ctx context.Context, a actor.Actor, v *stateport.ObservationRecord, state *observationState) (any, bool, error) {
	if state.EventSnapshot != nil {
		return *state.EventSnapshot, true, nil
	}
	q := eventsInput(state.Events)
	q.RunIDs, q.After = state.Events.RunIDs, state.Cursor
	a, q, err := s.prepareEvents(ctx, a, q, "events_wait")
	if err != nil {
		return nil, false, err
	}
	f := stateport.EventFilter{Repositories: q.repositories, Upstreams: issueEventUpstreams(a, q), After: state.Cursor, Limit: pageLimit(q.Limit, model.MaxEventPage), Kinds: q.Kinds, RunIDs: q.RunIDs, RefsGlob: q.RefsGlob}
	if q.Own {
		f.Actor = a.Identity
	}
	page, err := s.c.Events.Events(ctx, f)
	if err != nil {
		return nil, false, err
	}
	s.projectEvents(ctx, a, &page, q.Own)
	out := apicontract.EventResult{EventPage: page}
	// Time ends waiting, never ID-page eligibility. A gap is never consumed by timeout.
	if state.Events.Snapshot || len(page.Events) > 0 || page.Gap {
		return out, true, nil
	}
	state.Cursor = page.NextAfterID
	if !s.c.Now().Before(v.Deadline) {
		out.TimedOut = true
		return out, true, nil
	}
	return out, false, nil
}

func (s *Service) evaluatePromotionObservation(ctx context.Context, v *stateport.ObservationRecord) (any, bool, error) {
	out, settled, err := s.promotionOutcome(ctx, v.Target)
	if err != nil {
		return nil, false, err
	}
	if s.c.Now().Before(v.Deadline) {
		return out, settled, nil
	}
	// Promotion transitions are journal facts; the current object has no finish timestamp.
	page, err := s.c.Events.Events(ctx, stateport.EventFilter{Repositories: []string{v.Repo}, Kinds: []model.EventKind{model.EventPromotionFinished}, Limit: 500, InitialHistory: true})
	if err != nil {
		return nil, false, err
	}
	if page.Gap || page.HasMore {
		out.SnapshotNeeded = true
		return out, true, nil
	}
	return promotionDeadline(out, settled, page, v.Deadline), true, nil
}

func promotionDeadline(out apicontract.PromotionWaitResult, settled bool, page model.EventPage, deadline time.Time) apicontract.PromotionWaitResult {
	var proof time.Time
	for _, e := range page.Events {
		if out.Promotion != nil && e.PromotionID == out.Promotion.ID {
			proof = e.At
		}
	}
	if !settled {
		out.SnapshotNeeded = pendingPromotionSnapshot(out, proof, deadline)
		out.TimedOut = !out.SnapshotNeeded
		return out
	}
	if proof.IsZero() {
		out.SnapshotNeeded = true
		return out
	}
	if out.Publication != nil && out.Publication.UpdatedAt.After(proof) {
		proof = out.Publication.UpdatedAt
	}
	out.TimedOut = proof.After(deadline)
	return out
}

func pendingPromotionSnapshot(out apicontract.PromotionWaitResult, proof, deadline time.Time) bool {
	return out.Promotion != nil && out.Promotion.Status == model.PromotionPending && !proof.IsZero() && !proof.After(deadline)
}

// OpenBy and availability are live facts; only hold entry facts end an any wait.
func sameAnyHolds(a, b []model.HeldNotice) bool {
	return slices.EqualFunc(a, b, func(a, b model.HeldNotice) bool {
		a.OpenBy, b.OpenBy = time.Time{}, time.Time{}
		a.Actionable, a.Reason, b.Actionable, b.Reason = false, "", false, ""
		return reflect.DeepEqual(a, b)
	})
}
