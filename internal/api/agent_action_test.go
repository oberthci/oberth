package api

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/reponame"
	"github.com/oberthci/oberth/internal/stateport"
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
	now = now.Add(time.Hour + sessionActivityInterval)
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

// Helpers on one bridge name their own labels; their rows follow the bridge's
// connection, not only a row with the connection's label (#2614).
func TestAgentRowsFollowTheirClaimConnection(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	s := Server{config: Config{Registry: &Registry{entries: map[string]Tool{"issue_lock": {}}}, Runtime: Runtime{Now: func() time.Time { return now }}}}
	s.presence.now = s.config.Runtime.Now
	caller := presenceCaller("worker", "origin")
	req := rpcRequest{Method: "tools/call", ID: json.RawMessage(`1`), Params: json.RawMessage(`{"name":"issue_lock","arguments":{"id":1,"agent":"helper-a"},"_meta":{"io.oberth/leaseSession":"shared-bridge-00001","io.oberth/clientHost":"node"}}`)}
	c, err := s.rpcCaller(t.Context(), req, caller)
	if err != nil {
		t.Fatal(err)
	}
	key := func(agent string) string {
		return (model.IssueSession{Owner: "worker", Agent: agent, Host: "node"}).AgentKey()
	}
	rows := map[string]model.OnlineAgent{
		key("helper-a"): {Agent: "helper-a", Host: "node", Issues: []int64{1}, SessionRefs: []string{c.LeaseSession}},
		key("helper-b"): {Agent: "helper-b", Host: "node", Issues: []int64{2}, SessionRefs: []string{c.LeaseSession}},
		key("other"):    {Agent: "other", Host: "node", Issues: []int64{3}, SessionRefs: []string{"another-bridge-0001"}},
	}
	s.presence.ObserveAgents(caller.Actor, now, rows)
	for agent, want := range map[string]string{"helper-a": "connected", "helper-b": "connected", "other": "gone"} {
		row := rows[key(agent)]
		if row.State != want || (want == "connected") != (row.LastAction != nil && row.LastAction.Operation == "issue_lock") {
			t.Fatalf("%s row follows the wrong connection: %+v", agent, row)
		}
	}
	raw, err := json.Marshal(rows)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), c.LeaseSession) || strings.Contains(string(raw), "shared-bridge") {
		t.Fatalf("connection reference serialized: %s", raw)
	}
}

func TestBookedAgentPushMarkerAloneHasNoRepositoryGrant(t *testing.T) {
	row := stateport.AgentLeaseObservation{AgentLease: stateport.AgentLease{Scope: []string{reponame.PushOnlyScope}}}
	if _, ok := bookedAgent(row, apicontract.AgentRosterQuery{}); ok {
		t.Fatal("removing a push-only marker must preserve the empty selection")
	}
}

func agentObservationJSON(t *testing.T, p *agentPresence, a actor.Actor, now time.Time) []byte {
	t.Helper()
	rows := map[string]model.OnlineAgent{(model.IssueSession{Owner: "worker", Agent: "lane", Host: "display-host"}).AgentKey(): {Agent: "lane", Host: "display-host", Issues: []int64{1}}}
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
	now = now.Add(30*time.Minute + sessionActivityInterval)
	assertAgentObservation(t, &p, "git push", "gone")
	standalone := caller
	standalone.Agent = "cli-only"
	p.action(standalone, "ping", now)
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

func TestAgentActionCapacityPreservesDurableSessionEnd(t *testing.T) {
	now := time.Date(2026, 1, 1, 1, 0, 0, 0, time.UTC)
	firstEnd := now.Add(-30 * time.Minute)
	p := agentPresence{started: now.Add(-time.Hour), now: func() time.Time { return now }, sessions: map[string]leaseConnection{}}
	for i := range presenceLimit {
		end := now.Add(-10 * time.Minute)
		if i == 0 {
			end = firstEnd
		}
		ref := fmt.Sprint(i)
		p.sessions[ref] = leaseConnection{IssueSessionRecord: stateport.IssueSessionRecord{Ref: ref, Ended: &end, Last: end}}
	}
	if end := p.Ended("0"); end == nil || !end.Equal(firstEnd) {
		t.Fatal("fixture lost original end", end)
	}
	c := presenceCaller("worker", "origin")
	c.Agent, c.Host = "lane", "node"
	p.action(c, "git push", now)
	if end := p.Ended("0"); end == nil || !end.Equal(firstEnd) {
		t.Fatalf("activity eviction changed retired session end: got %v, want %v", end, firstEnd)
	}
	if _, ok := p.sessions["0"]; !ok {
		t.Fatal("activity removed a durable lifecycle record before retirement")
	}
	if len(p.sessions) != presenceLimit {
		t.Fatal("activity exceeded session capacity", len(p.sessions))
	}
}

func TestAgentActionCapacityEvictsOnlyTransientRecords(t *testing.T) {
	now := time.Date(2026, 1, 1, 1, 0, 0, 0, time.UTC)
	p := agentPresence{now: func() time.Time { return now }, sessions: map[string]leaseConnection{}}
	for i := range presenceLimit - 1 {
		end := now.Add(-time.Duration(i+1) * time.Second)
		p.sessions[fmt.Sprint(i)] = leaseConnection{IssueSessionRecord: stateport.IssueSessionRecord{Last: end, Ended: &end}}
	}
	end := now.Add(-presenceRetention - time.Hour)
	p.sessions["durable"] = leaseConnection{IssueSessionRecord: stateport.IssueSessionRecord{Ref: "durable-ref", Last: end, Ended: &end}}
	c := presenceCaller("worker", "origin")
	c.Agent, c.Host = "lane", "node"
	p.action(c, "git push", now)
	if _, ok := p.sessions["durable"]; !ok {
		t.Fatal("activity pruned a durable lifecycle record")
	}
	if _, ok := p.sessions[fmt.Sprint(presenceLimit-2)]; ok {
		t.Fatal("activity failed to evict the oldest transient record")
	}
	if len(p.sessions) != presenceLimit {
		t.Fatal("activity capacity changed", len(p.sessions))
	}
	assertAgentObservation(t, &p, "git push", "gone")
}

func TestAgentActivityRetirementPreservesKnownSessionEnds(t *testing.T) {
	now := time.Date(2026, 1, 1, 1, 0, 0, 0, time.UTC)
	firstEnd := now.Add(-2 * time.Hour)
	p := agentPresence{started: now.Add(-3 * time.Hour), now: func() time.Time { return now }, retired: map[string]time.Time{}}
	for i := range presenceLimit {
		end := now.Add(-time.Hour)
		if i == 0 {
			end = firstEnd
		}
		p.retired[fmt.Sprint(i)] = end
	}
	caller := presenceCaller("worker", "origin")
	caller.Agent, caller.Host = "lane", "node"
	p.action(caller, "ping", now)
	now = now.Add(presenceRetention + time.Minute)
	req := rpcRequest{Method: "ping", ID: json.RawMessage(`1`), Params: json.RawMessage(`{"_meta":{"io.oberth/leaseSession":"ordinary-bridge-0001","io.oberth/agent":"lane","io.oberth/clientHost":"node"}}`)}
	p.testSession(t, req, caller, now)
	if end := p.Ended("0"); end == nil || !end.Equal(firstEnd) {
		t.Fatalf("transient retirement displaced a known session end: got %v, want %v", end, firstEnd)
	}
	if _, ok := p.retired[""]; ok {
		t.Fatal("transient activity entered lifecycle retirement cache")
	}
}
