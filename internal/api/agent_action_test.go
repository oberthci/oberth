package api

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
)

func TestAgentLastActionAndSessionState(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	s := Server{config: Config{Registry: &Registry{entries: map[string]Tool{"run_wait": {}}}, Runtime: Runtime{Now: func() time.Time { return now }}}}
	s.presence.now = s.config.Runtime.Now
	caller := presenceCaller("worker", "origin")
	req := rpcRequest{Method: "tools/call", ID: json.RawMessage(`1`), Params: json.RawMessage(`{"name":"run_wait","arguments":{"id":"private-run","ref":"refs/heads/private","token":"private-token"},"_meta":{"io.oberth/leaseSession":"ordinary-bridge-0001","io.oberth/agent":"lane","io.oberth/clientHost":"node"}}`)}
	c, err := s.rpcCaller(t.Context(), req, caller)
	if err != nil {
		t.Fatal(err)
	}
	assertAgentObservation(t, &s.presence, "run_wait", "connected")
	req.Method, req.ID = apicontract.SessionEndMethod, nil
	if _, err := s.rpcCaller(t.Context(), req, caller); err != nil {
		t.Fatal(err)
	}
	assertAgentObservation(t, &s.presence, "run_wait", "gone")
	req.Method, req.ID = "tools/call", json.RawMessage(`2`)
	if _, err := s.rpcCaller(t.Context(), req, caller); err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Hour)
	assertAgentObservation(t, &s.presence, "run_wait", "gone")
	if s.presence.Ended(c.LeaseSession) == nil {
		t.Fatal("ended generation became live")
	}
	hidden := presenceCaller("reader", "mirror")
	raw := agentObservationJSON(t, &s.presence, hidden.Actor, now)
	if strings.Contains(string(raw), `"operation"`) {
		t.Fatalf("foreign scope exposed action: %s", raw)
	}
}

func agentObservationJSON(t *testing.T, p *agentPresence, a actor.Actor, now time.Time) []byte {
	t.Helper()
	rows := map[string]model.OnlineAgent{(model.IssueSession{Owner: "worker", Agent: "lane", Host: "node"}).Key(): {Agent: "lane", Host: "node", Issues: []int64{1}}}
	p.ObserveAgents(a, now, rows)
	raw, err := json.Marshal(rows)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func assertAgentObservation(t *testing.T, p *agentPresence, operation, state string) {
	t.Helper()
	raw := agentObservationJSON(t, p, presenceCaller("worker", "origin").Actor, p.now())
	if !strings.Contains(string(raw), `"operation":"`+operation+`"`) || !strings.Contains(string(raw), `"state":"`+state+`"`) {
		t.Fatalf("missing last action/session state: %s", raw)
	}
	for _, secret := range []string{"private-run", "refs/heads/private", "private-token", "ordinary-bridge-0001"} {
		if strings.Contains(string(raw), secret) {
			t.Fatalf("action leaked request data: %s", raw)
		}
	}
}

func TestAgentActionsDoNotPersistOrRefreshConnections(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	caller := presenceCaller("worker", "origin")
	writes := 0
	p := agentPresence{now: func() time.Time { return now }, storage: observationLockStore{check: func() error { writes++; return nil }}}
	req := rpcRequest{Method: "ping", ID: json.RawMessage(`1`), Params: json.RawMessage(`{"_meta":{"io.oberth/leaseSession":"ordinary-bridge-0001","io.oberth/agent":"lane","io.oberth/clientHost":"node"}}`)}
	ref := p.testSession(t, req, caller, now)
	caller.Agent, caller.Host = "lane", "node"
	now = now.Add(30 * time.Minute)
	p.action(caller, "git push", now)
	// A delayed older call cannot replace a newer action.
	p.action(caller, "ping", now.Add(-time.Minute))
	assertAgentObservation(t, &p, "git push", "connected")
	now = now.Add(30 * time.Minute)
	assertAgentObservation(t, &p, "git push", "gone")
	if writes != 1 || p.Ended(ref) == nil {
		t.Fatalf("activity persisted or renewed connection: writes=%d", writes)
	}
	for _, v := range p.sessions {
		raw, err := json.Marshal(v.IssueSessionRecord)
		if err != nil || strings.Contains(string(raw), "git push") {
			t.Fatal("durable record contains action", err)
		}
	}
}

func TestAgentActionSurvivesConcurrentSessionClose(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	caller := presenceCaller("worker", "origin")
	caller.Agent, caller.Host = "lane", "node"
	p := agentPresence{now: func() time.Time { return now }}
	req := rpcRequest{Method: "ping", ID: json.RawMessage(`1`), Params: json.RawMessage(`{"_meta":{"io.oberth/leaseSession":"ordinary-bridge-0001","io.oberth/agent":"lane","io.oberth/clientHost":"node"}}`)}
	p.testSession(t, req, caller, now)
	req.Method, req.ID = apicontract.SessionEndMethod, nil
	closing := p.prepareSession(req, caller, now)
	p.action(caller, "git push", now.Add(time.Second))
	p.commitSession(closing)
	assertAgentObservation(t, &p, "git push", "gone")
}

func TestAgentActionsDoNotCrossCredentialScopes(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	p := agentPresence{now: func() time.Time { return now }}
	visible := presenceCaller("worker", "origin")
	visible.Agent, visible.Host = "lane", "node"
	p.action(visible, "ping", now)
	hidden := visible
	hidden.CredentialID = "private-credential"
	hidden.Actor.Scope = []string{"private"}
	now = now.Add(time.Minute)
	p.action(hidden, "git push", now)
	assertAgentObservation(t, &p, "ping", "gone")
}
