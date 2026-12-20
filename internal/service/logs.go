package service

import (
	"context"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/stateport"
)

func (s *Service) PrepareRunLogs(ctx context.Context, c apicontract.Caller, q apicontract.RunLogsArgs) (apicontract.Call[apicontract.LogResult], error) {
	a, err := s.allow(ctx, c.Actor, "run_logs")
	if err != nil {
		return nil, err
	}
	r, err := s.resolveRun(ctx, a, runQuery{ID: q.ID, SHA: q.SHA, Repo: q.Repo})
	if err != nil {
		return nil, err
	}
	q.ID = r.ID
	return bounded(func(ctx context.Context) (apicontract.LogResult, error) {
		ctx = holdCallerContext(ctx, c)
		if q.Pattern != nil && *q.Pattern != "" {
			release, err := s.reserveScan(ctx, c.CredentialID)
			if err != nil {
				return apicontract.LogResult{}, err
			}
			defer release()
		}
		var reader actor.Actor
		out, err := authorizedRead(ctx, s, readAuthority{a, "run_logs"}, func(ctx context.Context, current actor.Actor) (apicontract.LogResult, error) {
			if _, err := s.resolveRepo(ctx, current, r.Repo); err != nil {
				return apicontract.LogResult{}, err
			}
			reader = current
			readArgs := q
			readArgs.ReaderIdentity = current.Identity
			return s.readLogs(ctx, r, readArgs)
		})
		if err == nil && !c.PassiveRead && !q.Containers && !q.SourceClose {
			if lookErr := s.lookAtLogHolds(ctx, reader, r, out.Selection); lookErr != nil {
				s.c.OnError(lookErr)
			}
		}
		return out, err
	}), nil
}

func (s *Service) readLogs(ctx context.Context, r stateport.Run, q apicontract.RunLogsArgs) (apicontract.LogResult, error) {
	purge, err := s.c.Runs.PurgeReceipt(ctx, r.ID)
	if err != nil && !isMissing(err) {
		return apicontract.LogResult{}, err
	}
	if purge.Completed {
		usage, err := s.c.Logs.Usage(ctx, r)
		return apicontract.LogResult{ID: r.ID, DisplayReason: reasonPurged, Usage: &usage}, err
	}
	reason := ""
	if q.SourceOffset != nil {
		var err error
		reason, err = s.prepareSourceRead(ctx, r, &q)
		if err != nil {
			return apicontract.LogResult{}, err
		}
	}
	out, err := s.c.Logs.Read(ctx, r, q)
	out.ID = r.ID
	if err == nil && reason != "" {
		out.Meta.Follow, out.Meta.Reason = false, reason
	}

	return out, err
}

func (s *Service) reserveScan(ctx context.Context, credential string) (func(), error) {
	key := credential
	if credential == "" {
		return nil, refuse(forbidden)
	}
	var gate chan struct{}
	for {
		s.mu.Lock()
		var exists bool
		gate, exists = s.scans[key]
		if !exists {
			break
		}
		s.mu.Unlock()
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-gate:
		}
	}
	gate = make(chan struct{})
	s.scans[key] = gate
	s.mu.Unlock()
	release := func() { s.mu.Lock(); delete(s.scans, key); close(gate); s.mu.Unlock() }
	select {
	case s.slots <- struct{}{}:
		return func() { <-s.slots; release() }, nil
	case <-ctx.Done():
		release()
		return nil, ctx.Err()
	}
}
