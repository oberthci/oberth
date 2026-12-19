package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

type observationState struct {
	Watcher       apicontract.Caller
	CommitSHA     string
	CommitTrigger model.RunTrigger
	Scope         []string
	Admin         bool
	Until         string
	Baseline      [32]byte
	EndCursor     int64
	Cursor        int64
	Delivered     []string
	Rearmed       []string `json:",omitempty"`
	Saved         []model.HeldNotice
	Incomplete    bool
	Events        apicontract.EventsWaitArgs
	EventSnapshot *apicontract.EventResult
	RunResult     *apicontract.WaitResult
}

func (s *Service) observationStore() (stateport.ObservationStore, error) {
	store, ok := s.c.Events.(stateport.ObservationStore)
	if !ok {
		return nil, refuse(unavailable)
	}
	return store, nil
}

func (s *Service) CreateTask(ctx context.Context, c apicontract.Caller, name string, raw json.RawMessage) (apicontract.Task, error) {
	store, err := s.observationStore()
	if err != nil {
		return apicontract.Task{}, err
	}
	a, err := s.allow(ctx, c.Actor, name)
	if err != nil {
		return apicontract.Task{}, err
	}
	now := s.c.Now().UTC()
	v := stateport.ObservationRecord{ID: s.c.NewID(), Owner: a.Identity, Tool: name, Status: "working", Revision: 1, Created: now, Updated: now, Expires: now.Add(25 * time.Hour)}
	state, timeout, err := s.registerObservation(ctx, a, &v, raw)
	if err != nil {
		return apicontract.Task{}, err
	}
	state.Watcher = c
	if name == "events_wait" && state.Events.Own {
		v.Session = c.LeaseSession
	}
	v.Deadline = now.Add(timeout)
	v.State, err = json.Marshal(state)
	if err != nil {
		return apicontract.Task{}, err
	}
	if err := s.settleOverdueObservations(ctx, c, store, now); err != nil {
		return apicontract.Task{}, err
	}
	if err := s.authorizeObservation(ctx, a, v, state); err != nil {
		return apicontract.Task{}, err
	}
	if err := store.InsertObservation(ctx, v); err != nil {
		return apicontract.Task{}, err
	}
	return observationTask(v), nil
}

// Settle only this owner's overdue orphans. No background timer or CI action.
func (s *Service) settleOverdueObservations(ctx context.Context, c apicontract.Caller, store stateport.ObservationStore, now time.Time) error {
	rows, err := store.OverdueObservations(ctx, c.Actor.Identity, now)
	if err != nil {
		return err
	}
	for _, old := range rows {
		if _, err := s.ReadTask(ctx, c, old.ID, false); err != nil {
			if code := publicerr.Classify(err).Code(); code != publicerr.Forbidden && code != publicerr.NotFound && code != publicerr.InvalidInput {
				return err
			}
			if _, err := s.allow(ctx, c.Actor, old.Tool); err != nil {
				return err
			}
			// Unreadable or inaccessible overdue Tasks cannot pin quota.
			old.Status, old.Updated, old.Revision = "cancelled", now, old.Revision+1
			old.Expires = minTime(maxTime(old.Expires, now.Add(time.Hour)), old.Created.Add(26*time.Hour))
			if _, err := store.SaveObservation(ctx, old, old.Revision-1); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *Service) registerObservation(ctx context.Context, a actor.Actor, v *stateport.ObservationRecord, raw json.RawMessage) (observationState, time.Duration, error) {
	switch v.Tool {
	case "events_wait":
		return s.registerEventObservation(ctx, a, raw)
	case "promote_status":
		return s.registerPromotionObservation(ctx, a, v, raw)
	default:
		return s.registerRunObservation(ctx, a, v, raw)
	}
}

func observationRunQuery(name string, raw json.RawMessage) (runQuery, string, string, int, error) {
	if name == "run_wait" {
		var q apicontract.RunWaitArgs
		err := json.Unmarshal(raw, &q)
		if err == nil {
			if err := validateAfterTask(q.AfterTask); err != nil {
				return runQuery{}, "", "", 0, err
			}
		}
		if !validWaitUntil(q.Until) {
			err = bad("until")
		}
		if q.AfterTask != "" && q.Until != "" && q.Until != "held" {
			err = bad("after_task")
		}
		// A cursor names a held continuation, so its Task recovery wins.
		if q.HoldEndCursor != 0 {
			err = taskWaitCursorError(q, "hold_end_cursor")
		}
		if len(q.AfterHolds) > 0 {
			err = taskWaitCursorError(q, "after_holds")
		}
		return runQuery{ID: q.ID}, q.Until, q.AfterTask, q.TimeoutS, err
	}
	if name != "commit_wait" {
		return runQuery{}, "", "", 0, bad("tool")
	}
	var q apicontract.WaitArgs
	err := json.Unmarshal(raw, &q)
	if q.HoldEndCursor != 0 {
		err = bad("hold_end_cursor")
	}
	return runQuery{ID: q.ID, Repo: q.Repo, SHA: q.SHA, Ref: q.Ref, Trigger: model.RunTrigger(q.Trigger)}, "finished", "", q.TimeoutS, err
}

func (s *Service) authorizeObservation(ctx context.Context, a actor.Actor, v stateport.ObservationRecord, state observationState) error {
	a, err := s.allow(ctx, a, v.Tool)
	if err != nil {
		return err
	}
	if a.Identity != v.Owner {
		return refuse(forbidden)
	}
	expected := actor.Actor{Scope: state.Scope, Admin: state.Admin}
	// A completed run observation stores no disclosure projection to bind to a role.
	if v.Status == "completed" && state.RunResult != nil {
		expected.Admin = a.Admin
	}
	if !sameReadAuthority(a, expected) {
		return refuse(forbidden)
	}
	if v.Tool == "events_wait" {
		q := eventsInput(state.Events)
		q.RunIDs = state.Events.RunIDs
		_, _, err = s.prepareEvents(ctx, a, q, v.Tool)
		return err
	}
	_, err = s.resolveRepo(ctx, a, v.Repo)
	return err
}

func (s *Service) ReadTask(ctx context.Context, c apicontract.Caller, id string, cancel bool) (apicontract.Task, error) {
	ctx = withNextRead(ctx, "run_wait")
	for range 8 {
		v, state, err := s.loadObservation(ctx, c, id)
		if err != nil {
			return apicontract.Task{}, err
		}
		if v.Status != "working" {
			return s.deliverObservation(ctx, c, v, state)
		}
		// loadObservation verified these saved privileges against current authority.
		a := c.Actor
		a.Scope, a.Admin = state.Scope, state.Admin
		var diagnostic error
		if cancel {
			v.Status = "cancelled"
		} else if diagnostic = s.materializeObservation(ctx, a, &v, &state); diagnostic != nil {
			if publicerr.Classify(diagnostic).Code() == publicerr.Forbidden {
				return apicontract.Task{}, diagnostic
			}
			v.Status, v.Error = "failed", observationError(v.ID)
		}
		saved, err := s.saveObservation(ctx, c, &v, state)
		if err != nil {
			return apicontract.Task{}, err
		}
		if saved {
			if diagnostic != nil {
				s.c.OnError(observationDiagnostic(v.ID, diagnostic))
			}
			return s.deliverObservation(ctx, c, v, state)
		}
	}
	return apicontract.Task{}, refuse(unavailable)
}

func (s *Service) deliverObservation(ctx context.Context, c apicontract.Caller, v stateport.ObservationRecord, state observationState) (apicontract.Task, error) {
	if v.Status != "completed" || state.RunResult == nil {
		return observationTask(v), nil
	}
	// Retain the task read's advice frame across evaluation and delivery.
	return authorizedRead(ctx, s, readAuthority{c.Actor, v.Tool}, func(_ context.Context, a actor.Actor) (apicontract.Task, error) {
		if err := s.authorizeObservation(ctx, a, v, state); err != nil {
			return apicontract.Task{}, err
		}
		r, err := s.c.Runs.Run(ctx, v.Target)
		if err != nil {
			return apicontract.Task{}, err
		}
		view, err := s.view(ctx, a, r)
		if err != nil {
			return apicontract.Task{}, err
		}
		out := *state.RunResult
		view.Next = taskWaitNext(v, state.Until, view.Next)
		out.Run = &view
		v.Result, _, err = encodeObservationResult(out)
		if err != nil {
			return apicontract.Task{}, err
		}
		return observationTask(v), nil
	})
}

// A Task's next wait keeps its own tool and until; only held continues by after_task.
func taskWaitNext(v stateport.ObservationRecord, until string, next *stepmodel.NextStep) *stepmodel.NextStep {
	if next == nil || next.Name != "run_wait" {
		return next
	}
	if v.Tool == "commit_wait" {
		return stepmodel.NextCall("commit_wait", map[string]any{"id": v.Target})
	}
	args := map[string]any{"id": v.Target}
	if until != "" {
		args["until"] = until
	}
	if until == "held" {
		args["after_task"] = v.ID
	}
	return stepmodel.NextCall("run_wait", args)
}

func observationDiagnostic(id string, err error) error {
	cause := errors.Unwrap(err)
	if cause == nil {
		return fmt.Errorf("observation %s: %w", id, err)
	}
	for next := errors.Unwrap(cause); next != nil; next = errors.Unwrap(cause) {
		cause = next
	}
	return fmt.Errorf("observation %s: %w; cause: %w", id, err, cause)
}

func (s *Service) saveObservation(ctx context.Context, c apicontract.Caller, v *stateport.ObservationRecord, state observationState) (bool, error) {
	store, err := s.observationStore()
	if err != nil {
		return false, err
	}
	revision := v.Revision
	v.Updated, v.Revision = s.c.Now().UTC(), revision+1
	if v.Status != "working" {
		v.Expires = minTime(maxTime(v.Expires, v.Updated.Add(time.Hour)), v.Created.Add(26*time.Hour))
	}
	v.State, err = json.Marshal(state)
	if err != nil {
		return false, err
	}
	// SaveObservation can only transition a working record. Keep its original
	// authority check even when this evaluation has just completed it.
	working := *v
	working.Status = "working"
	if err := s.authorizeObservation(ctx, c.Actor, working, state); err != nil {
		return false, err
	}
	return store.SaveObservation(ctx, *v, revision)
}

func (s *Service) loadObservation(ctx context.Context, c apicontract.Caller, id string) (stateport.ObservationRecord, observationState, error) {
	var state observationState
	store, err := s.observationStore()
	if err != nil {
		return stateport.ObservationRecord{}, state, err
	}
	v, err := store.Observation(ctx, c.Actor.Identity, id)
	if err != nil {
		return v, state, err
	}
	if err := json.Unmarshal(v.State, &state); err != nil {
		return v, state, observationStateRefusal(err)
	}
	return v, state, s.authorizeObservation(ctx, c.Actor, v, state)
}

func (s *Service) materializeObservation(ctx context.Context, a actor.Actor, v *stateport.ObservationRecord, state *observationState) error {
	value, ready, err := s.evaluateObservation(ctx, a, v, state)
	if err != nil || !ready {
		return err
	}
	return freezeObservationResult(v, state, value)
}

func freezeObservationResult(v *stateport.ObservationRecord, state *observationState, value any) error {
	result, overflow, err := encodeObservationResult(value)
	if overflow || err != nil {
		var previous observationState
		if restoreErr := json.Unmarshal(v.State, &previous); restoreErr != nil {
			return restoreErr
		}
		previous.Incomplete = true
		*state = previous
	}
	v.Result = result
	if err != nil {
		return err
	}
	// The frozen result now owns an immediate event snapshot's bytes.
	state.EventSnapshot = nil
	v.Status = "completed"
	if out, ok := value.(apicontract.WaitResult); ok && !overflow && out.Run != nil {
		// The run record owns raw evidence and structured facts. Only completion
		// metadata belongs here; render the referenced run for each delivery.
		out.Run = nil
		state.RunResult = &out
		v.Result = nil
	}
	return nil
}

func encodeObservationResult(value any) (json.RawMessage, bool, error) {
	data, err := json.Marshal(value)
	if err != nil {
		return nil, false, err
	}
	if len(data) > apicontract.ResponseBytes {
		result, err := json.Marshal(map[string]any{"resultType": "complete", "content": []map[string]string{{"type": "text", "text": `{"code":"invalid_input","reason":"Response exceeds its byte limit.","remedy":"Request a smaller page or a narrower observation."}`}}, "isError": true})
		return result, true, err
	}
	result, err := json.Marshal(map[string]any{"resultType": "complete", "content": []map[string]string{{"type": "text", "text": string(data)}}, "structuredContent": json.RawMessage(data), "isError": false})
	return result, false, err
}

func observationTask(v stateport.ObservationRecord) apicontract.Task {
	task := apicontract.Task{TaskID: v.ID, Status: v.Status, StatusMessage: observationPhrase(v.Status), CreatedAt: v.Created, LastUpdatedAt: v.Updated, TTLMS: v.Expires.Sub(v.Created).Milliseconds(), PollIntervalMS: apicontract.TaskPollInterval.Milliseconds()}
	switch v.Status {
	case "completed":
		task.Result = v.Result
	case "failed":
		task.Error = v.Error
	}
	return task
}

func observationError(id string) json.RawMessage {
	data, _ := json.Marshal(map[string]any{"code": -32603, "message": "Observation evaluation failed.", "data": map[string]string{"reason": "Observation evaluation failed.", "remedy": "Read the target's current state and attach a new observation.", "detail": "Reference: " + id}})
	return data
}

func observationPhrase(status string) string {
	switch status {
	case "working":
		return "Observing CI"
	case "completed":
		return "Observation complete"
	case "cancelled":
		return "Observation cancelled"
	default:
		return "Observation failed"
	}
}
func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}
func maxTime(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

func observationStateRefusal(cause error) error {
	return publicerr.New(publicerr.InvalidInput, "Task state cannot be read.", "Start a new run_wait without after_task.", cause)
}
