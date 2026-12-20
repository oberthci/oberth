package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/app"
	"github.com/oberthci/oberth/internal/client"
	"github.com/oberthci/oberth/internal/gitcache"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/store"
)

func TestReviewPushClaimCLIHolderLifecycle(t *testing.T) {
	for _, bridge := range []bool{false, true} {
		t.Run(fmt.Sprintf("bridge=%t", bridge), func(t *testing.T) {
			for _, mode := range []string{"handoff-after-push", "push-after-cli-claim", "append-renews-push-claim", "close-after-push", "release-after-push"} {
				t.Run(mode, func(t *testing.T) { checkReviewClaimLifecycle(t, bridge, mode, "lane") })
			}
		})
	}
}

type reviewClaimFixture struct {
	db    *store.Store
	batch stateport.BatchAcceptance
	issue model.Issue
	now   time.Time
	host  string
}

func newReviewClaimFixture(t *testing.T, agent string) *reviewClaimFixture {
	t.Helper()
	t.Setenv("OBERTH_AGENT", agent)
	f := &reviewClaimFixture{now: time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)}
	var err error
	f.db, err = openDefaultFixtureStore(t, filepath.Join(t.TempDir(), "state.db"), store.DefaultOptions(func() time.Time { return f.now }))
	reviewClaimOK(t, err)
	t.Cleanup(func() { reviewClaimOK(t, f.db.Close()) })
	action := stateport.Action{Actor: "operator"}
	reviewClaimOK(t, f.db.RegisterUpstream(t.Context(), action, stateport.Upstream{Name: "origin", Org: "team", Kind: "git", BaseURL: "https://oberth.ci", KeyName: "source"}))
	_, err = f.db.RegisterRepository(t.Context(), action, "origin/team/repo")
	reviewClaimOK(t, err)
	f.issue, err = f.db.CreateIssue(t.Context(), action, model.Issue{Kind: model.IssueManual, Title: "holder lifecycle", Repo: "origin/team/repo", Upstream: "origin"})
	reviewClaimOK(t, err)
	reviewClaimOK(t, f.db.RegisterKey(t.Context(), action, stateport.Key{Identity: "operator", Fingerprint: "pusher", Kind: "agent", ParkOnPush: true, Scope: []string{"origin"}}))
	owner := &serverOwners{c: &composition{store: f.db}}
	event := gitcache.ReceiveEvent{ID: "review-push", Repository: f.issue.Repo, Actor: "operator", Fingerprint: "pusher", Options: reviewHelperOptions(t, agent), Updates: []gitcache.RefUpdate{{Ref: fmt.Sprintf("refs/heads/fix/%d-work", f.issue.ID), NewSHA: strings.Repeat("a", 40)}}}
	received, err := owner.receive(t.Context(), event, reviewClaimSource{})
	reviewClaimOK(t, err)
	update := received.Updates[0].Request
	r := model.CIRequest{ReceiveID: received.ID, Repo: update.Repository, Ref: update.Ref.Name, Actor: update.Actor, ObjectSHA: update.Ref.ObjectSHA, Trigger: update.Trigger}
	f.batch = stateport.BatchAcceptance{ReceiveID: r.ReceiveID, Repository: r.Repo, Actor: r.Actor, ClaimAgent: received.ClaimAgent, ClaimHost: received.ClaimHost, Received: []model.CIRequest{r}}
	return f
}

func checkReviewClaimLifecycle(t *testing.T, bridge bool, mode, agent string) {
	t.Helper()
	f := newReviewClaimFixture(t, agent)
	command := reviewHolderCommand(t, f.bindings(), bridge)
	id := fmt.Sprint(f.issue.ID)
	if mode == "push-after-cli-claim" {
		command("issue_lock", map[string]any{"id": f.issue.ID}, "lock", id)
		f.now = f.now.Add(20 * time.Minute)
		_, err := f.db.AcceptBatch(t.Context(), f.batch)
		reviewClaimOK(t, err)
		lines, err := f.db.ReceiveClaims(t.Context(), f.batch.ReceiveID)
		reviewClaimOK(t, err)
		if len(lines) != 1 || !strings.Contains(lines[0], "claimed for 60m") {
			t.Fatalf("same holder's CLI claim (host %q) refused its push: %v", f.host, lines)
		}
		f.assertRenewed(t)
		return
	}
	_, err := f.db.AcceptBatch(t.Context(), f.batch)
	reviewClaimOK(t, err)
	f.now = f.now.Add(20 * time.Minute)
	switch mode {
	case "handoff-after-push":
		command("issue_update", map[string]any{"id": f.issue.ID, "work_status": "review"}, "update", id, "--work-status", "review")
	case "close-after-push":
		command("issue_close", map[string]any{"id": f.issue.ID}, "close", id)
	case "release-after-push":
		command("issue_lock", map[string]any{"id": f.issue.ID, "release": true}, "lock", id, "--release")
	default:
		command("issue_append", map[string]any{"id": f.issue.ID, "text": "progress"}, "append", id, "--text", "progress")
	}
	if mode == "append-renews-push-claim" {
		f.assertRenewed(t)
		return
	}
	got, err := f.db.Issue(t.Context(), f.issue.ID)
	reviewClaimOK(t, err)
	if got.Lock != nil || got.LastWorker == nil || got.LastWorker.EndedAt == nil {
		t.Fatal("holder action did not end claim", got)
	}
}

func (f *reviewClaimFixture) assertRenewed(t *testing.T) {
	t.Helper()
	got, err := f.db.Issue(t.Context(), f.issue.ID)
	reviewClaimOK(t, err)
	if got.Lock == nil || got.Lock.ExpiresAt != f.now.Add(time.Hour) {
		t.Fatalf("same holder did not renew push claim; CLI host=%q lock=%+v", f.host, got.Lock)
	}
}

func (f *reviewClaimFixture) bindings() apicontract.Bindings {
	b := fake.Bindings()
	b.IssueLock.Handler = apicontract.HandlerFunc[apicontract.IssueLockArgs, model.IssueLock](func(_ context.Context, c apicontract.Caller, q apicontract.IssueLockArgs) (apicontract.Call[model.IssueLock], error) {
		f.host = q.Host
		return func(ctx context.Context) (model.IssueLock, error) {
			err := f.db.ChangeIssueLock(ctx, stateport.Action{Actor: c.Actor.Identity}, stateport.IssueLockRequest{ID: q.ID, Owner: c.Actor.Identity, Agent: q.Agent, Release: q.Release, Display: model.IssueLockDisplay{Host: q.Host}})
			return model.IssueLock{}, err
		}, nil
	})
	b.IssueUpdate.Handler = apicontract.HandlerFunc[apicontract.IssueUpdateArgs, apicontract.IssueResult](func(_ context.Context, c apicontract.Caller, q apicontract.IssueUpdateArgs) (apicontract.Call[apicontract.IssueResult], error) {
		f.host = q.Host
		return func(ctx context.Context) (apicontract.IssueResult, error) {
			status := model.IssueWorkStatus(*q.WorkStatus)
			got, err := f.db.UpdateIssue(ctx, stateport.Action{Actor: c.Actor.Identity, IssueSession: model.IssueSession{Agent: q.Agent, Host: q.Host}}, model.IssuePatch{ID: q.ID, WorkStatus: &status})
			return apicontract.IssueResult{Issue: &got}, err
		}, nil
	})
	b.IssueAppend.Handler = apicontract.HandlerFunc[apicontract.IssueAppendArgs, apicontract.IssueResult](func(_ context.Context, c apicontract.Caller, q apicontract.IssueAppendArgs) (apicontract.Call[apicontract.IssueResult], error) {
		if q.Host != "" {
			return nil, fmt.Errorf("append supplied an implicit note host %q", q.Host)
		}
		f.host = c.Host
		return func(ctx context.Context) (apicontract.IssueResult, error) {
			got, err := f.db.UpdateIssue(ctx, stateport.Action{Actor: c.Actor.Identity, IssueSession: model.IssueSession{Agent: q.Agent, Host: c.Host}}, model.IssuePatch{ID: q.ID, Body: &q.Text})
			return apicontract.IssueResult{Issue: &got}, err
		}, nil
	})
	b.IssueClose.Handler = apicontract.HandlerFunc[apicontract.IssueCloseArgs, apicontract.IssueResult](func(_ context.Context, c apicontract.Caller, q apicontract.IssueCloseArgs) (apicontract.Call[apicontract.IssueResult], error) {
		f.host = q.Host
		return func(ctx context.Context) (apicontract.IssueResult, error) {
			got, err := f.db.Issue(ctx, q.ID)
			if err == nil {
				err = f.db.CloseIssue(ctx, stateport.Action{Actor: c.Actor.Identity, IssueSession: model.IssueSession{Agent: q.Agent, Host: q.Host}}, stateport.IssueClose{ID: q.ID, Revision: got.Revision})
			}
			return apicontract.IssueResult{}, err
		}, nil
	})
	return b
}

func reviewHolderCommand(t *testing.T, b apicontract.Bindings, bridge bool) func(string, map[string]any, ...string) {
	t.Helper()
	if !bridge {
		a, _, diag := fixture(t, b)
		return func(_ string, _ map[string]any, argv ...string) {
			t.Helper()
			if code := a.run(t.Context(), append([]string{"issue"}, argv...)); code != 0 {
				t.Fatalf("same holder command failed: %s", diag.String())
			}
		}
	}
	a, _ := boundMCPApplication(t, b)
	enc, dec := mcpPeer(t, a, []string{"mcp", "--profile", "pinned"})
	return func(tool string, args map[string]any, _ ...string) {
		t.Helper()
		frame := modernMCPFrame(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": tool, "arguments": args}})
		reviewClaimOK(t, enc.Encode(frame))
		var reply struct {
			Result struct{ IsError bool }
			Error  json.RawMessage
		}
		reviewClaimOK(t, dec.Decode(&reply))
		if reply.Error != nil || reply.Result.IsError {
			t.Fatalf("same holder bridge command failed: %+v", reply)
		}
	}
}

// Pass the helper's packet stream through option parsing and persisted JSON.
func reviewHelperOptions(t *testing.T, agent string) gitcache.PushOptions {
	t.Helper()
	session, err := client.LocalIssueSession(agent)
	reviewClaimOK(t, err)
	out, err := io.ReadAll(&agentPushInput{ReadCloser: io.NopCloser(helperAgentFixture("no-options")), agent: session.Agent, host: session.Host})
	reviewClaimOK(t, err)
	reader := bytes.NewReader(out)
	for {
		line, err := agentPacket(reader, 4096)
		reviewClaimOK(t, err)
		if line == nil {
			break
		}
	}
	var options []string
	for {
		line, err := agentPacket(reader, 1024)
		reviewClaimOK(t, err)
		if line == nil {
			break
		}
		options = append(options, string(line))
	}
	parsed, err := gitcache.ParsePushOptions(options)
	reviewClaimOK(t, err)
	raw, err := json.Marshal(gitcache.ReceiveEvent{Options: parsed})
	reviewClaimOK(t, err)
	var event gitcache.ReceiveEvent
	reviewClaimOK(t, json.Unmarshal(raw, &event))
	if event.Options.Host == "" {
		t.Fatal("helper did not carry local session host")
	}
	return event.Options
}

func reviewClaimOK(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// Only Checkout is used by the receive adapter; no execution is admitted here.
type reviewClaimSource struct{ app.Source }

func (reviewClaimSource) Checkout(_ context.Context, _ string, ref sourcecontract.Ref) (sourcecontract.Export, error) {
	return sourcecontract.Export{Ref: ref}, nil
}

func TestReviewDefaultPushClaimCLIHolderLifecycle(t *testing.T) {
	for _, bridge := range []bool{false, true} {
		t.Run(fmt.Sprint(bridge), func(t *testing.T) { checkReviewClaimLifecycle(t, bridge, "append-renews-push-claim", "") })
	}
}
