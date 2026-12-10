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
