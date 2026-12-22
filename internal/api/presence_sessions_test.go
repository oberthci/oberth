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

type sessionBoundaryFixture struct {
	p      agentPresence
	caller apicontract.Caller
	req    rpcRequest
	now    time.Time
	writes int
	fail   bool
}

func TestIssueSessionPersistsGenerationBoundaries(t *testing.T) {
	f := sessionBoundaryFixture{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	f.p = agentPresence{started: f.now, now: func() time.Time { return f.now }}
	f.p.storage = observationLockStore{check: func() error {
		f.writes++
		if f.fail {
			return errors.New("storage unavailable")
		}
		return nil
	}}
	f.caller = presenceCaller("holder", "origin")
	f.req = rpcRequest{Method: "tools/call", ID: json.RawMessage(`1`), Params: json.RawMessage(`{"_meta":{"io.oberth/leaseSession":"ordinary-bridge-0001"}}`)}
	ref := f.p.testSession(t, f.req, f.caller, f.now)
	if f.writes != 1 {
		t.Fatalf("generation start writes = %d, want 1", f.writes)
	}
	f.fail = true
	f.now = f.now.Add(30 * time.Second)
	next, err := f.p.session(t.Context(), f.req, f.caller, f.now)
	if err != nil || next != ref || f.writes != 1 {
		t.Fatalf("live call persisted session: ref=%q same=%v writes=%d err=%v", next, next == ref, f.writes, err)
	}
	f.now = f.now.Add(30 * time.Minute)
	if f.p.Ended(ref) != nil {
		t.Fatal("memory activity did not refresh idle deadline")
	}
	f.req.Method, f.req.ID = apicontract.SessionEndMethod, nil
	if _, err := f.p.session(t.Context(), f.req, f.caller, f.now); err == nil || f.p.Ended(ref) != nil {
		t.Fatal("failed durable close ended generation", err)
	}
	f.fail = false
	f.checkGenerationEnds(t, ref)
}

func (f *sessionBoundaryFixture) checkGenerationEnds(t *testing.T, ref string) {
	t.Helper()
	if f.p.testSession(t, f.req, f.caller, f.now) != ref || f.writes != 3 {
		t.Fatal("close did not persist same generation", f.writes)
	}
	if end := f.p.Ended(ref); end == nil || !end.Equal(f.now) {
		t.Fatal("close lost exact end", end)
	}
	f.now = f.now.Add(time.Minute)
	f.p.testSession(t, f.req, f.caller, f.now)
	if f.writes != 4 || !f.p.Ended(ref).Equal(f.now.Add(-time.Minute)) {
		t.Fatal("duplicate close changed generation end", f.writes)
	}
	f.req.Method, f.req.ID = "tools/call", json.RawMessage(`1`)
	fresh := f.p.testSession(t, f.req, f.caller, f.now)
	if fresh == ref || f.writes != 5 || f.p.Ended(fresh) != nil {
		t.Fatal("new generation boundaries changed", f.writes)
	}
	f.now = f.now.Add(time.Hour + sessionActivityInterval)
	if f.p.Ended(fresh) == nil {
		t.Fatal("idle generation did not end")
	}
	f.req.Method, f.req.ID = apicontract.SessionEndMethod, nil
	f.p.testSession(t, f.req, f.caller, f.now)
	if f.writes != 6 {
		t.Fatal("EOF did not persist an observed idle end", f.writes)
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
