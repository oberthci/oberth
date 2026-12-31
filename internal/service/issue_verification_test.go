package service_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/gitport"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestReleasedIssueNeedsVerification(t *testing.T) {
	p := people(t)
	m := newLeaseMCP(t, p)
	var created apicontract.IssueResult
	raw := m.call("issue_create", map[string]any{"title": "Live test", "body": "Try it", "repo": repository, "branch": "verify", "verify_live": true})
	if err := json.Unmarshal(raw, &created); err != nil || created.ID == 0 {
		t.Fatal(err, string(raw))
	}
	id := created.ID
	createWorkspace(t, p, apicontract.IssueCreateArgs{Title: "Other", Repo: repository})
	seedWorkspacePromotion(t, p, "verify", true)
	checkVerificationList(t, m, id)
	checkPendingVerification(t, p, id)
	verifier := workerCaller()
	verifier.Actor.Identity, verifier.Actor.Fingerprint = "reader", "reader-key"
	p.f.store.Actors[verifier.Actor.Fingerprint] = verifier.Actor
	q := apicontract.IssueAppendArgs{ID: id, Text: "Ran the live test", Verification: "confirm"}
	call, err := p.f.s.PrepareIssueAppend(t.Context(), verifier, q)
	got, err := execute(t.Context(), call, err)
	if err != nil || got.Issue.State != model.IssueClosed || got.Issue.AwaitingVerification != nil || !strings.Contains(got.Issue.Body, q.Text) {
		t.Fatal(got, err)
	}
	var closed model.Issue
	raw = m.call("issue_get", map[string]any{"id": id})
	if err := json.Unmarshal(raw, &closed); err != nil || closed.ClosedBy != verifier.Actor.Identity || closed.Revision != created.Issue.Revision+2 {
		t.Fatal(err, string(raw))
	}
}

func checkPendingVerification(t *testing.T, p *peopleFixture, id int64) {
	t.Helper()
	v, err := p.state.Issue(t.Context(), id)
	if err != nil || v.AwaitingVerification == nil || v.AwaitingVerification.Pusher != caller().Identity || v.AwaitingVerification.SHA != strings.Repeat("b", 40) {
		t.Fatal(v, err)
	}
	q := apicontract.IssueAppendArgs{ID: id, Agent: "reader", Text: "test", Verification: "confirm"}
	call, err := p.f.s.PrepareIssueAppend(t.Context(), workerCaller(), q)
	_, err = execute(t.Context(), call, err)
	requireCode(t, err, publicerr.Forbidden)
	c, err := p.f.s.PrepareIssueClose(t.Context(), workerCaller(), apicontract.IssueCloseArgs{ID: id})
	if _, err = execute(t.Context(), c, err); err == nil {
		t.Fatal("ordinary close bypassed verification")
	}
	events, err := p.state.Events(t.Context(), stateport.EventFilter{Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range events.Events {
		if e.IssueID == id && e.Kind == "issue.updated" && e.Summary == "Released, awaiting verification" {
			return
		}
	}
	t.Fatal("no verification event", events)
}

func TestRejectReleasedIssue(t *testing.T) {
	for _, name := range []string{"store", "fake"} {
		t.Run(name, func(t *testing.T) {
			checkRejectedRelease(t, name)

		})
	}
}

func reopenVerificationStore(t *testing.T, p *peopleFixture) {
	t.Helper()
	if err := p.state.Close(); err != nil {
		t.Fatal(err)
	}
	p.state = openLandedStore(t, p.f, p.path)
	p.f.c.People.Issues = p.state
	p.f.restart(t)
}

func TestVerificationOnExplicitLink(t *testing.T) {
	for _, name := range []string{"store", "fake"} {
		t.Run(name, func(t *testing.T) {
			p := people(t)
			if name == "fake" {
				p.f.c.People.Issues = p.f.store.native
				p.f.restart(t)
			}
			checkLiveFirstLink(t, p)
		})
	}
}

func checkLiveFirstLink(t *testing.T, p *peopleFixture) {
	t.Helper()
	early := createWorkspace(t, p, apicontract.IssueCreateArgs{Title: "Check new tag", Repo: repository, VerifyLive: true})
	seedWorkspacePromotion(t, p, "released", true)
	checkUnresolvedLiveLink(t, p, early)
	p.f.offset.Add(int64(time.Hour))
	p.f.git.Resolve = func(_ context.Context, _ string, ref string) (gitport.Ref, error) {
		sha := strings.Repeat("b", 40)
		return gitport.Ref{Name: ref, ObjectSHA: sha, CommitSHA: sha}, nil
	}
	v := createWorkspace(t, p, apicontract.IssueCreateArgs{Title: "Check old tag", Repo: repository, VerifyLive: true})
	link := func(id int64) (apicontract.IssueResult, error) {
		c, err := p.f.s.PrepareIssueUpdate(t.Context(), workerCaller(), apicontract.IssueUpdateArgs{ID: id, Branch: new("released")})
		return execute(t.Context(), c, err)
	}
	_, err := link(v.ID)
	requireCode(t, err, publicerr.InvalidTransition)
	get, err := p.f.s.PrepareIssueGet(t.Context(), adminCaller(), apicontract.IssueGetArgs{ID: v.ID})
	stored, err := execute(t.Context(), get, err)
	if err != nil || stored.Branch != "" || stored.AwaitingVerification != nil || stored.Revision != v.Revision {
		t.Fatal("refusal must not pin the old branch", stored, err)
	}
	result, err := link(early.ID)
	if err != nil || result.Issue.State != model.IssueOpen || result.Issue.ReleasedIn == "" || result.Issue.AwaitingVerification == nil || result.Issue.AwaitingVerification.Pusher != caller().Identity {
		t.Fatal(result, err)
	}
}

// The same issue must still be linkable once the cache recovers.
func checkUnresolvedLiveLink(t *testing.T, p *peopleFixture, early model.Issue) {
	t.Helper()
	link := func(id int64, branch string) (apicontract.IssueResult, error) {
		q := apicontract.IssueUpdateArgs{ID: id, Branch: &branch}
		call, err := p.f.s.PrepareIssueUpdate(t.Context(), workerCaller(), q)
		return execute(t.Context(), call, err)
	}
	p.f.git.Resolve = func(context.Context, string, string) (gitport.Ref, error) {
		return gitport.Ref{}, &gitport.UnavailableError{}
	}
	plain := createWorkspace(t, p, apicontract.IssueCreateArgs{Title: "Ordinary", Repo: repository})
	got, err := link(plain.ID, "released")
	if err != nil || got.Issue.Branch != "refs/heads/released" || got.Issue.State != model.IssueOpen {
		t.Fatal("ordinary link needs no proof of release", got, err)
	}
	_, err = link(early.ID, "released")
	requireCode(t, err, publicerr.InvalidTransition)
	p.f.git.Resolve = func(_ context.Context, _ string, ref string) (gitport.Ref, error) {
		sha := strings.Repeat("c", 40)
		return gitport.Ref{Name: ref, ObjectSHA: sha, CommitSHA: sha}, nil
	}
	for _, branch := range []string{"released", "unreceived"} {
		_, err = link(early.ID, branch)
		requireCode(t, err, publicerr.InvalidTransition)
	}
	call, err := p.f.s.PrepareIssueGet(t.Context(), adminCaller(), apicontract.IssueGetArgs{ID: early.ID})
	v, err := execute(t.Context(), call, err)
	if err != nil || v.Revision != early.Revision || v.Branch != "" || v.AwaitingVerification != nil {
		t.Fatal("unresolved head pinned a live check", v, err)
	}
}

func checkVerificationList(t *testing.T, m *leaseMCP, id int64) {
	t.Helper()
	var list apicontract.IssuePage
	raw := m.call("issue_list", map[string]any{"awaiting_verification": true})
	if err := json.Unmarshal(raw, &list); err != nil || len(list.Issues) != 1 || list.Issues[0].ID != id || list.Issues[0].State != model.IssueOpen || list.Issues[0].AwaitingVerification == nil || list.Total != 1 {
		t.Fatal(err, string(raw))
	}
	var pending model.Issue
	raw = m.call("issue_get", map[string]any{"id": id})
	if err := json.Unmarshal(raw, &pending); err != nil || pending.Delivery != "released" || pending.AwaitingVerification == nil {
		t.Fatal(err, string(raw))
	}
}

func checkRejectedRelease(t *testing.T, name string) {
	t.Helper()
	p := people(t)
	if name == "fake" {
		p.f.c.People.Issues = p.f.store.native
		p.f.restart(t)
	}
	v := createWorkspace(t, p, apicontract.IssueCreateArgs{Title: "Verify release", Repo: repository, Branch: "verify"})
	enable := apicontract.IssueUpdateArgs{ID: v.ID, VerifyLive: new(true)}
	call, err := p.f.s.PrepareIssueUpdate(t.Context(), workerCaller(), enable)
	_, err = execute(t.Context(), call, err)
	requireCode(t, err, publicerr.Forbidden)
	call, err = p.f.s.PrepareIssueUpdate(t.Context(), adminCaller(), enable)
	if _, err = execute(t.Context(), call, err); err != nil {
		t.Fatal(err)
	}
	seedWorkspacePromotion(t, p, "verify", true)
	filter := apicontract.IssueListArgs{AwaitingVerification: true}
	before := workspaceRead(t, p, filter)
	if len(before.Issues) != 1 || before.Issues[0].AwaitingVerification == nil || before.Issues[0].AwaitingVerification.Pusher != caller().Identity {
		t.Fatal(before)
	}
	if name == "store" {
		reopenVerificationStore(t, p)
	}
	checkInvalidDecisions(t, p, v)
	rejectPendingRelease(t, p, before.Issues[0])
	if name == "store" {
		reopenVerificationStore(t, p)
	}
	if after := workspaceRead(t, p, filter); after.Total != 0 || len(after.Issues) != 0 {
		t.Fatal(after)
	}
	closeCall, err := p.f.s.PrepareIssueClose(t.Context(), workerCaller(), apicontract.IssueCloseArgs{ID: v.ID})
	_, err = execute(t.Context(), closeCall, err)
	requireCode(t, err, publicerr.InvalidTransition)
	stale, err := p.f.s.PrepareIssueAppend(t.Context(), adminCaller(), apicontract.IssueAppendArgs{ID: v.ID, Verification: "confirm", Text: "Stale"})
	if _, err = execute(t.Context(), stale, err); err == nil {
		t.Fatal("confirmed rejected fix")
	}
	checkAdminDisposition(t, p, v.ID)
}

func checkAdminDisposition(t *testing.T, p *peopleFixture, id int64) {
	t.Helper()
	override, err := p.f.s.PrepareIssueClose(t.Context(), adminCaller(), apicontract.IssueCloseArgs{ID: id, Reason: "  "})
	_, err = execute(t.Context(), override, err)
	requireCode(t, err, publicerr.InvalidInput)
	override, err = p.f.s.PrepareIssueClose(t.Context(), adminCaller(), apicontract.IssueCloseArgs{ID: id, Reason: "Abandoned duplicate"})
	result, err := execute(t.Context(), override, err)
	if err != nil || result.Issue.State != model.IssueClosed || result.Issue.ClosedBy != admin().Identity {
		t.Fatal("administrative closure failed", result, err)
	}
	clearFlag, err := p.f.s.PrepareIssueUpdate(t.Context(), workerCaller(), apicontract.IssueUpdateArgs{ID: id, VerifyLive: new(false)})
	_, err = execute(t.Context(), clearFlag, err)
	requireCode(t, err, publicerr.InvalidTransition)
}

func checkInvalidDecisions(t *testing.T, p *peopleFixture, v model.Issue) {
	t.Helper()
	bad, err := p.f.s.PrepareIssueUpdate(t.Context(), workerCaller(), apicontract.IssueUpdateArgs{ID: v.ID, VerifyLive: new(false)})
	if _, err = execute(t.Context(), bad, err); err == nil {
		t.Fatal("disabled pending check")
	}
	for _, q := range []apicontract.IssueAppendArgs{{ID: v.ID, Verification: "reject", Text: "   "}, {ID: v.ID, Verification: "override", Text: "no"}} {
		c, err := p.f.s.PrepareIssueAppend(t.Context(), workerCaller(), q)
		if _, err = execute(t.Context(), c, err); err == nil {
			t.Fatal("invalid decision accepted", q)
		}
	}
}

func rejectPendingRelease(t *testing.T, p *peopleFixture, v model.Issue) {
	t.Helper()
	p.f.offset.Add(int64(time.Hour))
	q := apicontract.IssueAppendArgs{ID: v.ID, Verification: "reject", Text: "Still failing"}
	reject, err := p.f.s.PrepareIssueAppend(t.Context(), workerCaller(), q)
	result, err := execute(t.Context(), reject, err)
	if err != nil || result.Issue.State != model.IssueOpen || result.Issue.AwaitingVerification != nil || !result.Issue.VerifyLive || result.Issue.ReopenedAt == nil || result.Issue.Revision != v.Revision+1 || !strings.Contains(result.Issue.Body, q.Text) {
		t.Fatal(result, err)
	}
}
