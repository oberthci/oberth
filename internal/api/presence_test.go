package api

import (
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
)

func presenceCaller(identity, scope string) apicontract.Caller {
	return apicontract.Caller{CredentialID: "credential:" + identity, Actor: actor.Actor{Identity: identity, AuthMethod: "bearer", Scope: []string{scope}}}
}

func TestAgentPresenceConnectionScopePruningAndBounds(t *testing.T) {
	var p agentPresence
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	a := presenceCaller("worker", "origin")
	p.call(a, "peer-one", "claude", now)
	p.call(a, "peer-one", "claude", now.Add(time.Second))
	p.call(a, "peer-two", "", now)
	p.call(presenceCaller("hidden", "private"), "peer-three", "gemini", now)
	got := p.Online(a.Actor, now.Add(2*time.Second))
	if got.Count != 0 {
		t.Fatal(got)
	}
	last := p.LastCall(a.Actor, "worker", "origin/team/repo", now.Add(2*time.Second))
	if last == nil || last.Calls != 2 || last.Status != "online" || last.Summary != "last call 1s ago" {
		t.Fatal(last)
	}
	if p.LastCall(a.Actor, "hidden", "", now) != nil {
		t.Fatal("foreign presence disclosed")
	}
	if p.Online(a.Actor, now.Add(presenceOnline+time.Second)).Count != 0 {
		t.Fatal("offline connections counted")
	}
	if p.LastCall(a.Actor, "worker", "", now.Add(presenceRetention+time.Second)) != nil || len(p.connections) != 0 {
		t.Fatal("retention not pruned")
	}
}

func TestAgentPresenceBounds(t *testing.T) {
	var p agentPresence
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	a := presenceCaller("worker", "origin")
	for i := range presenceCredentialLimit + 10 {
		p.call(a, fmt.Sprint(i), "", now.Add(time.Duration(i)*time.Second))
	}
	if len(p.connections) != presenceCredentialLimit {
		t.Fatal(len(p.connections))
	}
	if _, ok := p.connections[presenceConnection{a.CredentialID, "0", ""}]; ok {
		t.Fatal("oldest connection not evicted")
	}
}

func TestAgentPresenceConcurrentCallsAndScopeChanges(t *testing.T) {
	var p agentPresence
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	a := presenceCaller("worker", "origin/team/repo")
	var wg sync.WaitGroup
	for range 16 {
		wg.Go(func() {
			for range 20 {
				p.call(a, "peer", "", now)
				p.Online(a.Actor, now)
				p.LastCall(a.Actor, a.Actor.Identity, "", now)
			}
		})
	}
	wg.Wait()
	if got := p.LastCall(a.Actor, a.Actor.Identity, "", now); got == nil || got.Calls != 320 {
		t.Fatal(got)
	}
	other := presenceCaller("reader", "origin/team/other")
	if p.Online(other.Actor, now).Count != 0 {
		t.Fatal("sibling repository scope leaked")
	}
	other.Actor.Scope = []string{"origin/team/repo/nested"}
	if p.Online(other.Actor, now).Count != 0 {
		t.Fatal("repository prefix treated as an upstream")
	}
	a.Actor.Scope = []string{"private"}
	p.call(a, "peer", "", now)
	if p.Online(other.Actor, now).Count != 0 {
		t.Fatal("old connection scope retained")
	}
}

func TestAgentPresenceVendorNames(t *testing.T) {
	for _, tc := range []struct {
		name, vendor string
		agent        bool
	}{
		{"claude-code", "claude", true}, {"codex", "chatgpt", true}, {"gemini-cli", "gemini", true},
		{"Claude Code 2", "claude", true}, {"OpenAI Codex desktop", "chatgpt", true}, {"Google Gemini CLI", "gemini", true},
		{"private host label", "other", true}, {"oberth", "", false}, {"", "", false}, {"oberth-web", "other", true},
	} {
		req := rpcRequest{Params: []byte(fmt.Sprintf(`{"_meta":{"io.modelcontextprotocol/clientInfo":{"name":%q}}}`, tc.name))}
		vendor, agent := presenceVendor(req, apicontract.Caller{})
		if vendor != tc.vendor || agent != tc.agent {
			t.Fatal(tc, vendor, agent)
		}
	}
}

func TestAgentPresencePortsVendorsAndCredentialIsolation(t *testing.T) {
	var p agentPresence
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	a := presenceCaller("worker", "origin")
	b := presenceCaller("other", "origin")
	p.call(b, "192.0.2.2:50000", "gemini", now)
	for i := range presenceLimit + 10 {
		p.call(a, fmt.Sprintf("192.0.2.1:%d", 10000+i), "claude", now)
	}
	if got := p.Online(a.Actor, now); got.Count != 0 {
		t.Fatal(got)
	}
	p.call(a, "192.0.2.1:50000", "chatgpt", now)
	p.call(a, "[2001:db8::1]:50000", "claude", now)
	p.call(a, "[2001:db8::1]:50001", "claude", now)
	if got := p.Online(a.Actor, now); got.Count != 0 {
		t.Fatal(got)
	}
	for i := range presenceLimit + 10 {
		p.call(a, fmt.Sprint("host", i), "claude", now.Add(time.Duration(i)*time.Millisecond))
	}
	if len(p.connections) != presenceCredentialLimit+1 || p.LastCall(b.Actor, b.Actor.Identity, "", now) == nil {
		t.Fatal("credential evicted another credential")
	}
}

func TestAgentPresenceOnlyVendorCountsDisclosed(t *testing.T) {
	var p agentPresence
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	unscoped := presenceCaller("private-unscoped-identity", "")
	unscoped.Actor.Scope = nil
	p.call(unscoped, "host", "", now)
	got := p.Online(presenceCaller("reader", "origin").Actor, now)
	raw, err := json.Marshal(got)
	if err != nil || got.Count != 0 || strings.Contains(string(raw), "by_actor") || strings.Contains(string(raw), unscoped.Actor.Identity) {
		t.Fatal(string(raw), err)
	}
}

func TestAgentPresenceGlobalBound(t *testing.T) {
	var p agentPresence
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	for i := range presenceLimit + 10 {
		p.call(presenceCaller(fmt.Sprint(i), "origin"), "host", "", now)
	}
	if len(p.connections) != presenceLimit {
		t.Fatal(len(p.connections))
	}
	if p.LastCall(presenceCaller("0", "origin").Actor, "0", "", now) == nil {
		t.Fatal("global cap evicted another credential")
	}
}

func TestPresenceHostMetadataFallsBackToPeer(t *testing.T) {
	for _, tc := range []struct{ host, want string }{{"laptop", "laptop"}, {"", "192.0.2.1:42"}, {"bad.host", "192.0.2.1:42"}} {
		raw, _ := json.Marshal(map[string]any{"_meta": map[string]any{apicontract.ClientHostMeta: tc.host}})
		if got := presenceHost(rpcRequest{Params: raw}, "192.0.2.1:42"); got != tc.want {
			t.Fatal(got, tc.want)
		}
	}
}

func TestPresenceCredentialAndClientClassification(t *testing.T) {
	for _, kind := range []string{"agent", "operator", "installer", ""} {
		for _, admin := range []bool{false, true} {
			c := presenceCaller("worker", "origin")
			c.Actor.Kind, c.Actor.Admin = kind, admin
			for _, name := range []string{"oberth", "OBERTH", "oberth-web", "", "Claude Code", "private label"} {
				raw, _ := json.Marshal(map[string]any{"_meta": map[string]any{apicontract.ClientInfoMeta: map[string]string{"name": name}}})
				vendor, agent := presenceVendor(rpcRequest{Params: raw}, c)
				want := name == "oberth-web" || name == "Claude Code" || name == "private label" || strings.EqualFold(name, "oberth") && kind == "agent" && !admin
				if agent != want || !want && vendor != "" {
					t.Fatalf("kind=%s admin=%t client=%s: %s %t", kind, admin, name, vendor, agent)
				}
			}
		}
	}
}

func TestIssueLeaseSessionLifecycleAndScope(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	p := agentPresence{started: now, now: func() time.Time { return now }}
	c := presenceCaller("holder", "origin")
	c.AgentVendor = "claude"
	req := rpcRequest{Method: "tools/call", ID: json.RawMessage(`1`), Params: json.RawMessage(`{"_meta":{"io.oberth/leaseSession":"bridge-session-0001","io.oberth/agent":"lane","io.oberth/clientHost":"node"}}`)}
	ref := p.testSession(t, req, c, now)
	if ref == "" || p.Ended(ref) != nil || p.Online(c.Actor, now.Add(model.IssueLeaseDuration-time.Nanosecond)).Count != 1 {
		t.Fatal("live session ended before lease window", ref)
	}
	// Same label is one agent, even with multiple live bridge connections.
	other := req
	other.Params = json.RawMessage(`{"_meta":{"io.oberth/leaseSession":"bridge-session-0002","io.oberth/agent":"lane","io.oberth/clientHost":"node"}}`)
	second := p.testSession(t, other, c, now)
	if second == ref || p.Online(c.Actor, now).Count != 1 {
		t.Fatal("sessions not deduplicated by label")
	}
	private := presenceCaller("reader", "private")
	if p.Online(private.Actor, now).Count != 0 {
		t.Fatal("session leaked outside scope")
	}
	req.Method = apicontract.SessionEndMethod
	req.ID = nil
	p.testSession(t, req, private, now.Add(time.Minute))
	if p.Ended(ref) != nil {
		t.Fatal("another credential ended the holder's session")
	}
	p.testSession(t, req, c, now.Add(time.Minute))
	if ended := p.Ended(ref); ended == nil || !ended.Equal(now.Add(time.Minute)) {
		t.Fatal("close notice not observed", ended)
	}
	other.Method = apicontract.SessionEndMethod
	other.ID = nil
	p.testSession(t, other, c, now.Add(time.Minute))
	if p.Online(c.Actor, now).Count != 0 {
		t.Fatal("ended sessions counted online")
	}
	p.checkEndedSessionDoesNotReopen(t, req, c, ref)

}

func (p *agentPresence) checkEndedSessionDoesNotReopen(t *testing.T, req rpcRequest, c apicontract.Caller, old string) {
	req.Method = "tools/call"
	req.ID = json.RawMessage(`1`)
	fresh := p.testSession(t, req, c, p.started.Add(2*time.Minute))
	if fresh == old || p.Ended(old) == nil || p.Ended(fresh) != nil {
		t.Fatal("late RPC reopened ended session")
	}
}

func TestIssueLeaseUnknownSessionEndsAfterRestart(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	ref := "previous-bridge"
	restarted := agentPresence{started: now.Add(time.Hour), now: func() time.Time { return now.Add(time.Hour) }}
	if ended := restarted.Ended(ref); ended == nil || !ended.Equal(restarted.started) {
		t.Fatal("restart retained phantom session")
	}
}

func TestObserverPresenceUsesMetadata(t *testing.T) {
	for _, name := range []string{"oberth-web", "fixture-client", "Claude Code"} {
		raw, _ := json.Marshal(map[string]any{"_meta": map[string]any{apicontract.ClientInfoMeta: map[string]string{"name": name}, apicontract.ObserverMeta: true}})
		if vendor, agent := presenceVendor(rpcRequest{Params: raw}, apicontract.Caller{}); agent || vendor != "" {
			t.Fatal("observer counted as an agent", name, vendor)
		}
	}
}
