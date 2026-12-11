package api

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/stateport"
)

func (p *agentPresence) testSession(t *testing.T, req rpcRequest, c apicontract.Caller, now time.Time) string {
	t.Helper()
	ref, err := p.session(t.Context(), req, c, now)
	if err != nil {
		t.Fatal(err)
	}
	return ref
}

type observationLockStore struct{ check func() error }

func (s observationLockStore) LoadIssueSessions(context.Context) (map[string]stateport.IssueSessionRecord, error) {
	return nil, nil
}
func (s observationLockStore) SaveIssueSession(context.Context, string, stateport.IssueSessionRecord, []string) error {
	return s.check()
}

func TestIssueLeasePersistenceDoesNotHoldObservationLock(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	p := agentPresence{started: now, now: func() time.Time { return now }}
	p.storage = observationLockStore{check: func() error {
		// Store writes can observe leases while holding the database writer slot.
		if !p.mu.TryLock() {
			return errors.New("database access holds session observation lock")
		}
		p.mu.Unlock()
		p.Ended("unknown")
		return nil
	}}
	req := rpcRequest{Method: "tools/call", ID: json.RawMessage(`1`), Params: json.RawMessage(`{"_meta":{"io.oberth/leaseSession":"ordinary-bridge-0001"}}`)}
	ref, err := p.session(t.Context(), req, presenceCaller("holder", "origin"), now)
	if err != nil || ref == "" {
		t.Fatal("session persistence can deadlock with lease observations", ref, err)
	}
}

func TestIssueSessionPersistsGenerationBoundaries(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	p := agentPresence{started: now, now: func() time.Time { return now }}
	writes := 0
	fail := false
	p.storage = observationLockStore{check: func() error {
		writes++
		if fail {
			return errors.New("storage unavailable")
		}
		return nil
	}}
	c := presenceCaller("holder", "origin")
	req := rpcRequest{Method: "tools/call", ID: json.RawMessage(`1`), Params: json.RawMessage(`{"_meta":{"io.oberth/leaseSession":"ordinary-bridge-0001"}}`)}
	ref := p.testSession(t, req, c, now)
	if writes != 1 {
		t.Fatalf("generation start writes = %d, want 1", writes)
	}
	fail = true
	now = now.Add(30 * time.Minute)
	next, err := p.session(t.Context(), req, c, now)
	if err != nil || next != ref || writes != 1 {
		t.Fatalf("live call persisted session: ref=%q same=%v writes=%d err=%v", next, next == ref, writes, err)
	}
	now = now.Add(30 * time.Minute)
	if p.Ended(ref) != nil {
		t.Fatal("memory activity did not refresh idle deadline")
	}
	req.Method, req.ID = apicontract.SessionEndMethod, nil
	if _, err := p.session(t.Context(), req, c, now); err == nil || p.Ended(ref) != nil {
		t.Fatal("failed durable close ended generation", err)
	}
	fail = false
	if p.testSession(t, req, c, now) != ref || writes != 3 {
		t.Fatal("close did not persist same generation", writes)
	}
	if end := p.Ended(ref); end == nil || !end.Equal(now) {
		t.Fatal("close lost exact end", end)
	}
	now = now.Add(time.Minute)
	p.testSession(t, req, c, now)
	if writes != 4 || !p.Ended(ref).Equal(now.Add(-time.Minute)) {
		t.Fatal("duplicate close changed generation end", writes)
	}
	req.Method, req.ID = "tools/call", json.RawMessage(`1`)
	fresh := p.testSession(t, req, c, now)
	if fresh == ref || writes != 5 || p.Ended(fresh) != nil || p.Ended(ref) == nil {
		t.Fatal("new generation boundaries changed", writes)
	}
	now = now.Add(time.Hour)
	if p.Ended(fresh) == nil {
		t.Fatal("idle generation did not end")
	}
	req.Method, req.ID = apicontract.SessionEndMethod, nil
	p.testSession(t, req, c, now)
	if writes != 6 {
		t.Fatal("EOF did not persist an observed idle end", writes)
	}
}

func TestIssueSessionUnknownEndDoesNotCreateGeneration(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	writes := 0
	p := agentPresence{started: now, now: func() time.Time { return now }, storage: observationLockStore{check: func() error { writes++; return nil }}}
	req := rpcRequest{Method: apicontract.SessionEndMethod, Params: json.RawMessage(`{"_meta":{"io.oberth/leaseSession":"unused-bridge-0001"}}`)}
	ref := p.testSession(t, req, presenceCaller("holder", "origin"), now)
	if ref != "" || writes != 0 || len(p.sessions) != 0 {
		t.Fatal("unknown EOF created a generation", ref, writes, len(p.sessions))
	}
}
