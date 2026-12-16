package api

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestIssueSessionCapacityIsOptionalAndBounded(t *testing.T) {
	for _, global := range []bool{false, true} {
		t.Run(map[bool]string{false: "credential", true: "installation"}[global], func(t *testing.T) {
			checkIssueSessionCapacity(t, global)
		})
	}
}

func checkIssueSessionCapacity(t *testing.T, global bool) {
	t.Helper()
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	writes := 0
	p := agentPresence{started: now, now: func() time.Time { return now }, storage: observationLockStore{check: func() error { writes++; return nil }}}
	c := presenceCaller("holder", "origin")
	first := capacitySessionRequest("first-bridge-0001")
	firstRef := p.testSession(t, first, c, now)
	p.fillSessionCapacity(t, global, first, c)
	count, before := len(p.sessions), writes
	overflow := capacitySessionRequest("overflow-bridge-0001")
	for range 3 {
		ref, err := p.session(t.Context(), overflow, c, now)
		if err != nil || ref == "" || p.Ended(ref) == nil || p.Ended(firstRef) != nil {
			t.Fatalf("capacity blocked work or displaced a live session: ref=%q err=%v", ref, err)
		}
		assertCapacityClaimEnded(t, p.observedCapacityClaim(t, ref), now)
	}
	if len(p.sessions) != count || writes != before {
		t.Fatal("unregistered sessions grew memory or storage", len(p.sessions), writes)
	}
	if ref := p.testSession(t, first, c, now); ref != firstRef {
		t.Fatal("full capacity changed an existing generation")
	}
	first.Method, first.ID = apicontract.SessionEndMethod, nil
	p.testSession(t, first, c, now)
	ref := p.testSession(t, overflow, c, now)
	if p.Ended(ref) != nil || writes != before+2 {
		t.Fatal("EOF did not immediately allow a persisted live generation", writes)
	}
	assertCapacityClaimLive(t, p.observedCapacityClaim(t, ref), now)
}

func (p *agentPresence) fillSessionCapacity(t *testing.T, global bool, first rpcRequest, c apicontract.Caller) {
	t.Helper()
	now := p.now()
	if global {
		for i := range presenceLimit - 1 {
			p.sessions[fmt.Sprint(i)] = leaseConnection{IssueSessionRecord: stateport.IssueSessionRecord{Ref: fmt.Sprint(i), Credential: "other", Last: now}}
		}
	} else {
		for i := range presenceCredentialLimit - 1 {
			p.testSession(t, capacitySessionRequest(fmt.Sprintf("fixture-bridge-%04d", i)), c, now)
		}
		// Another credential still has room; it cannot end our sessions.
		other := presenceCaller("other", "origin")
		if ref := p.testSession(t, first, other, now); p.Ended(ref) != nil {
			t.Fatal("one credential exhausted another's capacity")
		}
		closeReq := first
		closeReq.Method, closeReq.ID = apicontract.SessionEndMethod, nil
		p.testSession(t, closeReq, other, now)
	}
}

func capacitySessionRequest(id string) rpcRequest {
	params, _ := json.Marshal(map[string]any{"_meta": map[string]string{apicontract.LeaseSessionMeta: id}})
	return rpcRequest{Method: "ping", ID: json.RawMessage(`1`), Params: params}
}

func (p *agentPresence) observedCapacityClaim(t *testing.T, ref string) model.IssueLock {
	t.Helper()
	lock := model.IssueLock{SessionRef: ref, ExpiresAt: p.now().Add(model.IssueLeaseDuration)}
	stateport.ObserveIssueSession(stateport.WithSessionEnds(t.Context(), p), &lock)
	return lock
}

func assertCapacityClaimEnded(t *testing.T, lock model.IssueLock, now time.Time) {
	t.Helper()
	if lock.SessionRef == "" || lock.EndedAt == nil || lock.Live(now) {
		t.Fatal("unregistered bridge claim did not end as an unknown session", lock)
	}
}

func assertCapacityClaimLive(t *testing.T, lock model.IssueLock, now time.Time) {
	t.Helper()
	if lock.SessionRef == "" || !lock.Live(now) {
		t.Fatal("EOF did not immediately free a live session place", lock)
	}
}
