package api

import (
	"encoding/json"
	"fmt"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"testing"
	"time"
)

func TestIssueLeaseIdleSessionExpiresAndReclaimsCapacity(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	p := agentPresence{started: now, now: func() time.Time { return now }}
	c := presenceCaller("holder", "origin")
	var first string
	for i := range sessionCredentialLimit {
		req := rpcRequest{Method: "tools/call", ID: json.RawMessage(`1`), Params: json.RawMessage(fmt.Sprintf(`{"_meta":{"io.oberth/leaseSession":"idle-bridge-%04d","io.oberth/agent":"lane","io.oberth/clientHost":"node"}}`, i))}
		ref := p.testSession(t, req, c, now)
		if ref == "" {
			t.Fatal("session refused before cap")
		}
		if i == 0 {
			first = ref
		}
	}
	if p.Online(c.Actor, now.Add(model.IssueLeaseDuration-time.Nanosecond)).Count != 1 {
		t.Fatal("session expired early")
	}
	end := now.Add(model.IssueLeaseDuration + sessionActivityInterval)
	if p.Online(c.Actor, end).Count != 0 {
		t.Fatal("idle session remains online")
	}
	lock := model.IssueLock{SessionRef: first, ExpiresAt: end.Add(time.Hour), RunLive: true}
	stateport.ObserveIssueSession(stateport.WithSessionEnds(t.Context(), &p), &lock)
	if lock.Live(end) {
		t.Fatal("idle session's run kept lease live")
	}
	if !p.sessionRoom(c.CredentialID, end, false) {
		t.Fatal("idle sessions exhausted credential cap")
	}
}

func TestIssueLeaseReconnectKeepsReferenceAcrossRestart(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	c := presenceCaller("holder", "origin")
	req := rpcRequest{Method: "tools/call", ID: json.RawMessage(`1`), Params: json.RawMessage(`{"_meta":{"io.oberth/leaseSession":"restart-bridge-0001","io.oberth/agent":"lane","io.oberth/clientHost":"node"}}`)}
	original := agentPresence{started: now, now: func() time.Time { return now }}
	ref := original.testSession(t, req, c, now)
	restarted := agentPresence{sessions: original.sessions, started: now.Add(time.Minute), now: func() time.Time { return now.Add(time.Minute) }}
	if next := restarted.testSession(t, req, c, now.Add(time.Minute)); next != ref {
		t.Fatalf("reconnect replaced ref: %s != %s", next, ref)
	}
	lock := model.IssueLock{SessionRef: ref, ExpiresAt: now.Add(time.Hour)}
	stateport.ObserveIssueSession(stateport.WithSessionEnds(t.Context(), &restarted), &lock)
	if !lock.Live(now.Add(time.Minute)) {
		t.Fatal("reconnected lease ended without a holder write")
	}
}

func TestIssueLeaseTrafficRefreshesOnlyItsSession(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	p := agentPresence{started: now, now: func() time.Time { return now }}
	c := presenceCaller("holder", "origin")
	req := rpcRequest{Method: "tools/call", ID: json.RawMessage(`1`), Params: json.RawMessage(`{"_meta":{"io.oberth/leaseSession":"active-bridge-0001","io.oberth/agent":"lane","io.oberth/clientHost":"node"}}`)}
	active := p.testSession(t, req, c, now)
	req.Params = json.RawMessage(`{"_meta":{"io.oberth/leaseSession":"silent-bridge-0001","io.oberth/agent":"lane","io.oberth/clientHost":"node"}}`)
	silent := p.testSession(t, req, c, now)
	now = now.Add(30 * time.Minute)
	req.Params = json.RawMessage(`{"_meta":{"io.oberth/leaseSession":"active-bridge-0001","io.oberth/agent":"lane","io.oberth/clientHost":"node"}}`)
	if p.testSession(t, req, c, now) != active {
		t.Fatal("traffic replaced session ref")
	}
	now = now.Add(30*time.Minute + sessionActivityInterval)
	if p.Ended(active) != nil {
		t.Fatal("refreshed session expired early")
	}
	if end := p.Ended(silent); end == nil || !end.Equal(now) {
		t.Fatal("idle end not observed at exact window", end)
	}
	now = now.Add(30*time.Minute + sessionActivityInterval)
	if p.Ended(active) == nil {
		t.Fatal("lease read did not end idle session")
	}
	fresh := p.testSession(t, req, c, now)
	if fresh == active || p.Ended(active) == nil || p.Ended(fresh) != nil {
		t.Fatal("late call revived ended session")
	}
}
