package service

import (
	"context"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/stateport"
)

// taskHoldWaitKey carries only the current read's pending-hold hint. It adds
// no durable state or second lookup to decide whether to wake this request.
type taskHoldWaitKey struct{}

// WaitTask owns only this request's subscription. Disconnecting leaves the
// durable observation intact; every wake and final delivery rechecks authority.
func (s *Service) WaitTask(ctx context.Context, c apicontract.Caller, id string) (apicontract.Task, error) {
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	deadline, _ := ctx.Deadline()
	// Leave time to encode and deliver the already-read state before expiry.
	idle, stopIdle := context.WithDeadline(ctx, deadline.Add(-time.Second))
	defer stopIdle()
	v, state, err := s.loadObservation(ctx, c, id)
	if err != nil {
		return apicontract.Task{}, err
	}
	scope, err := s.taskChangeScope(ctx, c, v, state)
	if err != nil {
		return apicontract.Task{}, err
	}
	scope.Observations = []string{id}
	sub := s.c.Events.Subscribe(scope)
	defer func() { sub.Close() }()
	for {
		pending := false
		read := context.WithValue(ctx, taskHoldWaitKey{}, &pending)
		task, readErr := s.ReadTask(read, c, id, false)
		if readErr != nil || task.Status != "working" {
			return task, readErr
		}
		changed := sub.C
		if v.Tool == "commit_wait" && v.Target == "" {
			current, _, loadErr := s.loadObservation(ctx, c, id)
			if loadErr != nil {
				return apicontract.Task{}, loadErr
			}
			if current.Target != "" {
				scope := taskRunChangeScope(current)
				scope.Observations = []string{id}
				next := s.c.Events.Subscribe(scope)
				sub.Close()
				sub = next
				v = current
				ready := make(chan struct{})
				close(ready)
				changed = ready
			}
		}
		if !s.waitTaskChange(idle, changed, v.Deadline, pending) {
			return s.taskWaitResult(ctx, task)
		}
	}
}

func (s *Service) waitTaskChange(idle context.Context, changed <-chan struct{}, deadline time.Time, pending bool) bool {
	delay := deadline.Sub(s.c.Now())
	if pending {
		delay = min(delay, time.Second)
	}
	wake, cancel := context.WithTimeout(idle, delay)
	defer cancel()
	if apicontract.WaitTaskChange(wake, changed, s.ctx.Done()) {
		return true
	}
	// Only our timer restarts evaluation. Drain, shutdown and request expiry
	// still end this open question without touching its durable observation.
	return wake.Err() != nil && idle.Err() == nil && s.ctx.Err() == nil
}

func (s *Service) taskChangeScope(ctx context.Context, c apicontract.Caller, v stateport.ObservationRecord, state observationState) (stateport.ChangeScope, error) {
	switch v.Tool {
	case "promote_status":
		return stateport.ChangeScope{Repositories: []string{v.Repo}}, nil
	case "events_wait":
		q := eventsInput(state.Events)
		q.RunIDs = state.Events.RunIDs
		a, prepared, err := s.prepareEvents(ctx, c.Actor, q, v.Tool)
		if err != nil {
			return stateport.ChangeScope{}, err
		}
		return eventChangeScope(a, prepared), nil
	default:
		return taskRunChangeScope(v), nil
	}
}

func (s *Service) taskWaitResult(ctx context.Context, task apicontract.Task) (apicontract.Task, error) {
	if ctx.Err() != nil {
		return apicontract.Task{}, ctx.Err()
	}
	if s.ctx.Err() != nil {
		return apicontract.Task{}, refuse(unavailable)
	}
	return task, nil
}

func taskRunChangeScope(v stateport.ObservationRecord) stateport.ChangeScope {
	if v.Target == "" {
		return stateport.ChangeScope{Repositories: []string{v.Repo}}
	}
	return stateport.ChangeScope{Runs: []string{v.Target}, Invalidations: []string{v.Repo}}
}
