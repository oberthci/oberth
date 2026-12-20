package main

import (
	"context"
	"encoding/json"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/store"
)

// Helpers share one identity and one bridge; each names its own agent label
// in its tool calls. Their claims keep the labels, so the agents count sees
// two agents, and each helper can still write to the issue it holds (#2614).
func TestBridgeHelpersKeepTheirAgentLabels(t *testing.T) {
	t.Setenv("OBERTH_AGENT", "root")
	now := fake.NewClock().Now()
	db, err := openDefaultFixtureStore(t, filepath.Join(t.TempDir(), "state.db"), store.DefaultOptions(func() time.Time { return now }))
	reviewClaimOK(t, err)
	t.Cleanup(func() { reviewClaimOK(t, db.Close()) })
	action := stateport.Action{Actor: "operator"}
	reviewClaimOK(t, db.RegisterUpstream(t.Context(), action, stateport.Upstream{Name: "origin", Org: "team", Kind: "git", BaseURL: "https://oberth.ci", KeyName: "source"}))
	_, err = db.RegisterRepository(t.Context(), action, "origin/team/repo")
	reviewClaimOK(t, err)
	issues := map[string]model.Issue{}
	for _, agent := range []string{"helper-a", "helper-b"} {
		issues[agent], err = db.CreateIssue(t.Context(), action, model.Issue{Kind: model.IssueManual, Title: "work for " + agent, Repo: "origin/team/repo", Upstream: "origin"})
		reviewClaimOK(t, err)
	}
	b := bridgeHelperIssueTools(db)
	caller := apicontract.Caller{Actor: actor.Actor{Identity: "operator", Kind: "agent"}, CredentialID: "credential"}
	a, _, _ := fixtureAgentLeases(t, b, caller, db)
	a = withMCPProfile(t, a)
	enc, dec := mcpPeer(t, a, []string{"mcp", "--profile", "pinned"})
	serial := 0
	call := func(tool string, args map[string]any) json.RawMessage {
		t.Helper()
		serial++
		reviewClaimOK(t, enc.Encode(modernMCPFrame(map[string]any{"jsonrpc": "2.0", "id": serial, "method": "tools/call", "params": map[string]any{"name": tool, "arguments": args}})))
		var reply json.RawMessage
		reviewClaimOK(t, dec.Decode(&reply))
		id, _ := json.Marshal(serial)
		payload, refused, _, err := apicontract.ToolPayloadForID(reply, id)
		if err != nil || refused {
			t.Fatalf("%s through the bridge failed: %s (%v)", tool, reply, err)
		}
		return payload
	}
	for agent, v := range issues {
		var got model.IssueLock
		wire := call("issue_lock", map[string]any{"id": v.ID, "agent": agent, "host": "node-a", "vendor": "claude"})
		reviewClaimOK(t, json.Unmarshal(wire, &got))
		if got.Agent != agent || got.Owner != "operator" || got.Host == "" || got.Host == "node-a" {
			t.Fatalf("bridge lock reply lost the supplied labels: %+v", got)
		}
	}
	// A holder write names the same label; a lost label would refuse it as another holder's.
	call("issue_update", map[string]any{"id": issues["helper-a"].ID, "agent": "helper-a", "host": "node-a", "work_status": ""})
	assertHelperClaims(t, db, issues, now)
}

func bridgeHelperIssueTools(db *store.Store) apicontract.Bindings {
	b := fake.Bindings()
	b.IssueLock.Handler = apicontract.HandlerFunc[apicontract.IssueLockArgs, model.IssueLock](func(_ context.Context, c apicontract.Caller, q apicontract.IssueLockArgs) (apicontract.Call[model.IssueLock], error) {
		return func(ctx context.Context) (model.IssueLock, error) {
			err := db.ChangeIssueLock(ctx, stateport.Action{Actor: c.Actor.Identity}, stateport.IssueLockRequest{ID: q.ID, Owner: c.Actor.Identity, Agent: c.Agent, Display: model.IssueLockDisplay{Host: c.Host, Vendor: q.Vendor}})
			if err != nil {
				return model.IssueLock{}, err
			}
			got, err := db.Issue(ctx, q.ID)
			if err != nil {
				return model.IssueLock{}, err
			}
			return *got.Lock, nil
		}, nil
	})
	b.IssueUpdate.Handler = apicontract.HandlerFunc[apicontract.IssueUpdateArgs, apicontract.IssueResult](func(_ context.Context, c apicontract.Caller, q apicontract.IssueUpdateArgs) (apicontract.Call[apicontract.IssueResult], error) {
		return func(ctx context.Context) (apicontract.IssueResult, error) {
			status := model.IssueWorkStatus(*q.WorkStatus)
			got, err := db.UpdateIssue(ctx, stateport.Action{Actor: c.Actor.Identity, IssueSession: model.IssueSession{Agent: c.Agent, Host: c.Host}}, model.IssuePatch{ID: q.ID, WorkStatus: &status})
			return apicontract.IssueResult{Issue: &got}, err
		}, nil
	})
	return b
}

func assertHelperClaims(t *testing.T, db *store.Store, issues map[string]model.Issue, now time.Time) {
	t.Helper()
	page, err := db.ScopedIssues(t.Context(), stateport.IssueScope{Upstreams: []string{"origin"}}, model.IssueFilter{Working: true, Workspace: true, State: "open", Limit: 20})
	reviewClaimOK(t, err)
	online := model.OnlineAgents(page.LeaseAgents, true)
	if online.Count != 2 || online.ByVendor["claude"] != 2 || len(online.Rows) != 2 {
		t.Fatalf("two helper labels of one identity must count as two agents: %+v", online)
	}
	leases, err := db.LiveAgentLeases(t.Context(), now)
	reviewClaimOK(t, err)
	for agent, v := range issues {
		got, err := db.Issue(t.Context(), v.ID)
		reviewClaimOK(t, err)
		assertHelperLock(t, got.Lock, agent, leases)
		if !slices.ContainsFunc(online.Rows, func(row model.OnlineAgent) bool {
			return row.Agent == agent && slices.Contains(row.Issues, v.ID)
		}) {
			t.Fatalf("helper %s missing matching claim", agent)
		}
	}
}

func assertHelperLock(t *testing.T, lock *model.IssueLock, agent string, leases []stateport.AgentLeaseObservation) {
	t.Helper()
	if lock == nil || lock.Agent != agent || lock.Owner != "operator" || lock.Vendor != "claude" {
		t.Fatalf("lock lost the given label: %+v", lock)
	}
	if !slices.ContainsFunc(leases, func(lease stateport.AgentLeaseObservation) bool {
		return lease.ID != "" && lease.Label == lock.Session()
	}) {
		t.Fatalf("helper %s missing matching lease", agent)
	}
}
