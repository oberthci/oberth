package service

import (
	"context"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/stateport"
)

// WaitTask owns only this request's subscription. Disconnecting leaves the
// durable observation intact; every wake and final delivery rechecks authority.
func (s *Service) WaitTask(ctx context.Context, c apicontract.Caller, id string) (apicontract.Task, error) {
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	deadline, _ := ctx.Deadline()
	// Leave time to encode and deliver the already-read state before expiry.
	idle, stopIdle := context.WithDeadline(ctx, deadline.Add(-100*time.Millisecond))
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
	defer sub.Close()
	for {
		task, readErr := s.ReadTask(ctx, c, id, false)
		if readErr != nil || task.Status != "working" {
			return task, readErr
		}
		select {
		case <-sub.C:
			if idle.Err() != nil {
				return task, nil
			}
		case <-idle.Done():
			if ctx.Err() != nil {
				return apicontract.Task{}, ctx.Err()
			}
			return task, nil
		case <-s.ctx.Done():
			return apicontract.Task{}, refuse(unavailable)
		case <-ctx.Done():
			return apicontract.Task{}, ctx.Err()
		}
	}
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
		return stateport.ChangeScope{Runs: []string{v.Target}, Invalidations: []string{v.Repo}}, nil
	}
}
