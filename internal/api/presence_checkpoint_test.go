package api

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/stateport"
)

func TestIssueSessionActivityCheckpointBound(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	records := activitySessionRecords{}
	writes := 0
	p := agentPresence{started: now, now: func() time.Time { return now }}
	p.storage = checkpointStore{records, func() error { writes++; return nil }}
	c := presenceCaller("holder", "origin")
	req := rpcRequest{Method: "ping", ID: json.RawMessage(`1`), Params: json.RawMessage(`{"_meta":{"io.oberth/leaseSession":"ordinary-bridge-0001"}}`)}
	ref := p.testSession(t, req, c, now)
	for minute := range 3 {
		now = p.started.Add(time.Duration(minute) * time.Minute)
		var wg sync.WaitGroup
		for range 100 {
			wg.Go(func() { p.testSession(t, req, c, now) })
		}
		wg.Wait()
		if writes != minute+1 {
			t.Fatalf("100 concurrent calls in minute %d: writes=%d want=%d", minute, writes, minute+1)
		}
		now = now.Add(time.Minute - time.Nanosecond)
		p.testSession(t, req, c, now)
		if writes != minute+1 {
			t.Fatalf("call before interval boundary wrote: %d", writes)
		}
	}
	// Recreate from saved records after the last actual call's full idle hour.
	// The coalesced call is covered even at the edge of the checkpoint window.
	now = now.Add(time.Hour - time.Nanosecond)
	recovered := agentPresence{started: now, now: p.now, sessions: map[string]leaseConnection{}}
	for key, v := range records {
		recovered.sessions[key] = leaseConnection{IssueSessionRecord: v}
	}
	if p.Ended(ref) != nil || recovered.Ended(ref) != nil {
		t.Fatal("checkpoint lost accepted activity before its idle hour")
	}
	now = now.Add(2 * time.Nanosecond)
	if p.Ended(ref) == nil || recovered.Ended(ref) == nil || !p.Ended(ref).Equal(*recovered.Ended(ref)) {
		t.Fatal("checkpoint extended idle bound across restart")
	}
	t.Logf("300 concurrent calls plus 3 edge calls: %d durable writes over 3 minutes", writes)
}

type checkpointStore struct {
	activitySessionRecords
	check func() error
}

func (s checkpointStore) SaveIssueSession(ctx context.Context, key string, v stateport.IssueSessionRecord, forgotten []string) error {
	if err := s.check(); err != nil {
		return err
	}
	return s.activitySessionRecords.SaveIssueSession(ctx, key, v, forgotten)
}

func TestIssueSessionFailedCheckpointDoesNotAdvanceWindow(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	records := activitySessionRecords{}
	fail := false
	p := agentPresence{started: now, now: func() time.Time { return now }, storage: checkpointStore{records, func() error {
		if fail {
			return errors.New("storage unavailable")
		}
		return nil
	}}}
	c := presenceCaller("holder", "origin")
	req := rpcRequest{Method: "ping", ID: json.RawMessage(`1`), Params: json.RawMessage(`{"_meta":{"io.oberth/leaseSession":"ordinary-bridge-0001"}}`)}
	ref := p.testSession(t, req, c, now)
	id, label := leaseSessionLabel(req, c.Actor.Identity)
	key := issueSessionKey(c.CredentialID, label, id)
	before := p.sessions[key]
	now, fail = now.Add(time.Minute), true
	if _, err := p.session(t.Context(), req, c, now); err == nil {
		t.Fatal("failed checkpoint accepted traffic")
	}
	if !p.sessions[key].ActiveThrough.Equal(before.ActiveThrough) {
		t.Fatal("failed checkpoint advanced saved window")
	}
	fail = false
	if p.testSession(t, req, c, now) != ref || !records[key].Last.Equal(now) {
		t.Fatal("next call did not persist same generation")
	}
}

func TestIssueSessionCheckpointPreservesConcurrentObservation(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	p := agentPresence{started: now, now: func() time.Time { return now }}
	c := presenceCaller("holder", "origin")
	req := rpcRequest{Method: "ping", ID: json.RawMessage(`1`), Params: json.RawMessage(`{"_meta":{"io.oberth/leaseSession":"ordinary-bridge-0001"}}`)}
	ref := p.testSession(t, req, c, now)
	p.storage = observationLockStore{check: func() error {
		// Cross the old idle deadline while a checkpoint is in flight.
		now = now.Add(time.Minute)
		if p.Ended(ref) != nil {
			t.Error("writer observed an expired session during active checkpoint")
		}
		return nil
	}}
	now = now.Add(time.Hour)
	if p.testSession(t, req, c, now) != ref || p.Ended(ref) != nil {
		t.Fatal("successful checkpoint preserved a stale idle end")
	}
}

type refusedSessionBooking struct{ stateport.AgentLeases }

func (refusedSessionBooking) BookAgentLease(context.Context, string, stateport.AgentLease, string) (bool, error) {
	return false, nil
}

func TestIssueSessionRejectedActivityKeepsIdleEnd(t *testing.T) {
	for _, path := range []string{"checkpoint", "booking"} {
		t.Run(path, func(t *testing.T) {
			now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
			records := activitySessionRecords{}
			s := Server{config: Config{AgentLeases: refusedSessionBooking{}}}
			p := &s.presence
			p.started, p.now, p.storage = now, func() time.Time { return now }, records
			c := presenceCaller("holder", "origin")
			req := rpcRequest{Method: "ping", ID: json.RawMessage(`1`), Params: json.RawMessage(`{"_meta":{"io.oberth/leaseSession":"ordinary-bridge-0001","io.oberth/agent":"child"}}`)}
			ref := p.testSession(t, req, c, now)
			id, label := leaseSessionLabel(req, c.Actor.Identity)
			key := issueSessionKey(c.CredentialID, label, id)
			now = now.Add(59 * time.Minute)
			if path == "booking" {
				booking := stateport.AgentLease{ID: "child", Bridge: "bridge", Session: id, Label: label, Started: now}
				if accepted, err := s.saveAgentBooking(t.Context(), req, c, booking); accepted || err != nil {
					t.Fatal("expected booking refusal", accepted, err)
				}
			} else {
				p.storage = observationLockStore{check: func() error { return errors.New("storage unavailable") }}
				if _, err := p.session(t.Context(), req, c, now); err == nil {
					t.Fatal("expected checkpoint failure")
				}
			}
			now = records[key].IdleEnd()
			if end := p.Ended(ref); end == nil || !end.Equal(now) {
				t.Fatalf("rejected activity changed idle end: live process=%v, durable=%v", end, now)
			}
		})
	}
}
