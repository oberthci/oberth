package api

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestConversationSessionIdentity(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	records := activitySessionRecords{}
	p := &agentPresence{started: now, now: func() time.Time { return now }, storage: records}
	c := presenceCaller("worker", "origin")
	c.CredentialID = "credential-one"
	c.AgentLease = stateport.AgentLease{ID: "lease", Session: "bridge-session-0001", Label: model.IssueSession{Owner: c.Actor.Identity, Agent: "lane", Host: "node"}}
	call := func(conversation, root string) string {
		raw, _ := json.Marshal(map[string]any{"_meta": map[string]any{apicontract.LeaseSessionMeta: "bridge-session-0001", "antigravity.google/conversation_id": conversation, "antigravity.google/root_conversation_id": root}})
		return p.testSession(t, rpcRequest{Method: "tools/call", ID: json.RawMessage(`1`), Params: raw}, c, now)
	}
	first := call("conversation-one-0001", "")
	if first != call("conversation-one-0001", "") {
		t.Fatal("conversation lost its session")
	}
	second := call("conversation-two-0002", "")
	if first == second {
		t.Fatal("conversations share a session")
	}
	if first != call("subagent-session-0001", "conversation-one-0001") {
		t.Fatal("subagent lost root session")
	}
	fallback := call("", "")
	if fallback == first || fallback == second || call("bad", "") != fallback {
		t.Fatal("missing or malformed conversation changed fallback")
	}
	c.CredentialID = "credential-two"
	other := call("conversation-one-0001", "")
	if other == first {
		t.Fatal("conversation crossed credential boundary")
	}
	c.CredentialID = "credential-one"
	now = now.Add(time.Minute)
	if call("conversation-one-0001", "") != first {
		t.Fatal("renewal changed generation")
	}
	p = recoverConversationPresence(p, records)
	p.testSession(t, rpcRequest{Method: apicontract.SessionEndMethod}, c, now)
	requireConversationsEnded(t, p, []string{first, second, fallback})
	if p.Ended(other) != nil {
		t.Fatal("bridge close crossed credentials")
	}
}

func recoverConversationPresence(p *agentPresence, records activitySessionRecords) *agentPresence {
	recovered := &agentPresence{started: p.started, now: p.now, storage: records, sessions: map[string]leaseConnection{}}
	for key, record := range records {
		recovered.sessions[key] = leaseConnection{IssueSessionRecord: record}
	}
	return recovered
}

func requireConversationsEnded(t *testing.T, p *agentPresence, refs []string) {
	t.Helper()
	for _, ref := range refs {
		if p.Ended(ref) == nil {
			t.Fatal("bridge close lost conversation")
		}
	}
}

func TestConversationSessionKeepsLabelValidation(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	p := agentPresence{started: now, now: func() time.Time { return now }}
	req := rpcRequest{Method: "tools/call", ID: json.RawMessage(`1`), Params: json.RawMessage(`{"_meta":{"io.oberth/agent":"invalid label","antigravity.google/conversation_id":"conversation-one-0001"}}`)}
	if ref := p.testSession(t, req, presenceCaller("worker", "origin"), now); ref != "" {
		t.Fatal("conversation bypassed session label validation")
	}
}
