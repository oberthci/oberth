package service_test

import (
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
	"strings"
	"testing"
	"time"
)

func TestIssueLeaseSessionsAppendAndExpiredReads(t *testing.T) {
	for _, real := range []bool{false, true} {
		t.Run(map[bool]string{true: "store", false: "fake"}[real], func(t *testing.T) {
			checkIssueLeaseSession(t, real)
		})
	}
}

func checkIssueLeaseSession(t *testing.T, real bool) {
	p := people(t)
	if !real {
		p.f.c.People.Issues = p.f.store.native
		p.f.restart(t)
	}
	one, two := createTask(t, p, "origin", "first"), createTask(t, p, "origin", "second")
	c := workerCaller()
	claimIssueLeaseSet(t, p, []model.Issue{one, two})
	edit, err := p.f.s.PrepareIssueUpdate(t.Context(), c, apicontract.IssueUpdateArgs{ID: one.ID, Agent: "lane-2", Host: "node", WorkStatus: new("review")})
	_, err = execute(t.Context(), edit, err)
	requireCode(t, err, publicerr.Conflict)
	note, err := p.f.s.PrepareIssueAppend(t.Context(), c, apicontract.IssueAppendArgs{ID: one.ID, Agent: "coordinator", Host: "node", Text: "review verdict"})
	result, err := execute(t.Context(), note, err)
	if err != nil || !strings.Contains(result.Issue.Body, "[coordinator@node · unverified]\nreview verdict") {
		t.Fatal("append refused or lost author", result, err)
	}
	p.f.offset.Add(int64(30 * time.Minute))
	renew, err := p.f.s.PrepareIssueLock(t.Context(), c, apicontract.IssueLockArgs{ID: one.ID, Agent: "lane-1", Host: "node"})
	_, err = execute(t.Context(), renew, err)
	if err != nil {
		t.Fatal(err)
	}
	p.f.offset.Add(int64(40 * time.Minute))
	list, err := p.f.s.PrepareIssueList(t.Context(), c, apicontract.IssueListArgs{Working: true})
	page, err := execute(t.Context(), list, err)
	if err != nil || page.Total != 2 || page.Counts.Working != 2 {
		t.Fatal("set renewal not visible", page, err)
	}
	checkExpiredIssueLease(t, p, two.ID)
}

func claimIssueLeaseSet(t *testing.T, p *peopleFixture, issues []model.Issue) {
	c := workerCaller()
	for _, v := range issues {
		call, err := p.f.s.PrepareIssueLock(t.Context(), c, apicontract.IssueLockArgs{ID: v.ID, Agent: "lane-1", Host: "node"})
		_, err = execute(t.Context(), call, err)
		if err != nil {
			t.Fatal(err)
		}
		edit, err := p.f.s.PrepareIssueUpdate(t.Context(), c, apicontract.IssueUpdateArgs{ID: v.ID, Agent: "lane-1", Host: "node", WorkStatus: new("")})
		_, err = execute(t.Context(), edit, err)
		if err != nil {
			t.Fatal(err)
		}
	}
}

func checkExpiredIssueLease(t *testing.T, p *peopleFixture, id int64) {
	c := workerCaller()
	p.f.offset.Add(int64(140*time.Minute + time.Nanosecond))
	get, err := p.f.s.PrepareIssueGet(t.Context(), c, apicontract.IssueGetArgs{ID: id})
	expired, err := execute(t.Context(), get, err)
	if err != nil || expired.Lock != nil || expired.LastWorker == nil || expired.LastWorker.Agent != "lane-1" {
		t.Fatal("expiry not derived on get", expired, err)
	}
	many, err := p.f.s.PrepareIssueGetMany(t.Context(), c, apicontract.IssueGetManyArgs{IDs: []int64{id}})
	batch, err := execute(t.Context(), many, err)
	if err != nil || batch.Issues[0].Issue.Lock != nil || batch.Issues[0].Issue.LastWorker == nil {
		t.Fatal("get-many expiry differs", batch, err)
	}
}

func TestIssueLeaseCoordinatorReleaseAndOverride(t *testing.T) {
	t.Parallel()
	for _, real := range []bool{false, true} {
		t.Run(map[bool]string{false: "fake", true: "store"}[real], func(t *testing.T) {
			t.Parallel()
			p := people(t)
			if !real {
				p.f.c.People.Issues = p.f.store.native
				p.f.restart(t)
			}
			for _, status := range []string{"review", "waiting", "closed", "holder-close", "break", "same-review", "session"} {
				t.Run(status, func(t *testing.T) {
					// Cases stay serial: status variants use one store and lease session.
					checkCoordinatorRelease(t, p, status)
				})
			}
		})
	}
}
func leaseClaim(t *testing.T, p *peopleFixture, c apicontract.Caller, q apicontract.IssueLockArgs) {
	t.Helper()
	call, err := p.f.s.PrepareIssueLock(t.Context(), c, q)
	_, err = execute(t.Context(), call, err)
	if err != nil {
		t.Fatal(err)
	}
}
func leaseStatus(t *testing.T, p *peopleFixture, c apicontract.Caller, q apicontract.IssueUpdateArgs) {
	t.Helper()
	call, err := p.f.s.PrepareIssueUpdate(t.Context(), c, q)
	_, err = execute(t.Context(), call, err)
	if err != nil {
		t.Fatal(err)
	}
}
func leaseRead(t *testing.T, p *peopleFixture, c apicontract.Caller, id int64) model.Issue {
	t.Helper()
	call, err := p.f.s.PrepareIssueGet(t.Context(), c, apicontract.IssueGetArgs{ID: id})
	v, err := execute(t.Context(), call, err)
	if err != nil {
		t.Fatal(err)
	}
	return v
}
func checkCoordinatorRelease(t *testing.T, p *peopleFixture, status string) {
	holder := workerCaller()
	holder.LeaseSession = "bridge-reference"
	v := createTask(t, p, "origin", status)
	leaseClaim(t, p, holder, apicontract.IssueLockArgs{ID: v.ID, Agent: "lane", Host: "node"})
	before := leaseRead(t, p, holder, v.ID)
	if before.Revision != v.Revision || before.Lock == nil {
		t.Fatal(before)
	}
	admin := adminCaller()
	bad, err := p.f.s.PrepareIssueUpdate(t.Context(), admin, apicontract.IssueUpdateArgs{ID: v.ID, WorkStatus: new("")})
	_, err = execute(t.Context(), bad, err)
	requireCode(t, err, publicerr.Conflict)
	leaseStatus(t, p, admin, apicontract.IssueUpdateArgs{ID: v.ID, WorkStatus: new(""), Reason: "coordinator intervention"})
	c := coordinatorLeaseCase{p: p, holder: holder, v: v}
	c.release(t, status)
	after := leaseRead(t, p, admin, v.ID)
	if after.Lock != nil || after.LastWorker == nil || after.LastWorker.Agent != "lane" {
		t.Fatal("lease was not released", after)
	}
	leaseStatus(t, p, admin, apicontract.IssueUpdateArgs{ID: v.ID, WorkStatus: new("")})
}

type coordinatorLeaseCase struct {
	p      *peopleFixture
	holder apicontract.Caller
	v      model.Issue
}

func (c coordinatorLeaseCase) release(t *testing.T, status string) {
	p, holder, v := c.p, c.holder, c.v
	switch status {
	case "closed":
		call, err := p.f.s.PrepareIssueClose(t.Context(), adminCaller(), apicontract.IssueCloseArgs{ID: v.ID, Reason: "coordinator close"})
		_, err = execute(t.Context(), call, err)
		if err != nil {
			t.Fatal(err)
		}
	case "holder-close":
		call, err := p.f.s.PrepareIssueClose(t.Context(), holder, apicontract.IssueCloseArgs{ID: v.ID, Agent: "lane", Host: "node"})
		_, err = execute(t.Context(), call, err)
		if err != nil {
			t.Fatal(err)
		}
	case "break":
		leaseClaim(t, p, adminCaller(), apicontract.IssueLockArgs{ID: v.ID, Release: true, Takeover: true, Reason: "coordinator break"})
	case "same-review":
		leaseStatus(t, p, holder, apicontract.IssueUpdateArgs{ID: v.ID, Agent: "lane", Host: "node", WorkStatus: new("review")})
		leaseClaim(t, p, holder, apicontract.IssueLockArgs{ID: v.ID, Agent: "lane", Host: "node"})
		leaseStatus(t, p, holder, apicontract.IssueUpdateArgs{ID: v.ID, Agent: "lane", Host: "node", WorkStatus: new("review")})
	case "session":
		ctx := stateport.WithSessionEnds(t.Context(), fixedLeaseEnd{p.f.c.Now()})
		call, err := p.f.s.PrepareIssueUpdate(ctx, adminCaller(), apicontract.IssueUpdateArgs{ID: v.ID, WorkStatus: new("review")})
		_, err = execute(ctx, call, err)
		if err != nil {
			t.Fatal("ended session still fenced", err)
		}
	default:
		leaseStatus(t, p, holder, apicontract.IssueUpdateArgs{ID: v.ID, Agent: "lane", Host: "node", WorkStatus: &status, WaitingReason: new("Needs coordinator input")})
	}
}

type fixedLeaseEnd struct{ at time.Time }

func (e fixedLeaseEnd) Ended(string) *time.Time { return &e.at }

func TestIssueLeaseEventsSeparateContentRevisions(t *testing.T) {
	p := people(t)
	v := createTask(t, p, "origin", "events")
	holder := workerCaller()
	claim, err := p.f.s.PrepareIssueLock(t.Context(), holder, apicontract.IssueLockArgs{ID: v.ID, Agent: "lane", Host: "node"})
	_, err = execute(t.Context(), claim, err)
	if err != nil {
		t.Fatal(err)
	}
	p.f.offset.Add(int64(time.Minute))
	renew, err := p.f.s.PrepareIssueUpdate(t.Context(), holder, apicontract.IssueUpdateArgs{ID: v.ID, Agent: "lane", Host: "node", Title: &v.Title})
	out, err := execute(t.Context(), renew, err)
	if err != nil || out.Issue.Revision != v.Revision {
		t.Fatal("renew manufactured content revision", out, err)
	}
	release, err := p.f.s.PrepareIssueUpdate(t.Context(), holder, apicontract.IssueUpdateArgs{ID: v.ID, Agent: "lane", Host: "node", WorkStatus: new("review")})
	_, err = execute(t.Context(), release, err)
	if err != nil {
		t.Fatal(err)
	}
	events, err := p.state.Events(t.Context(), stateport.EventFilter{Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	counts := map[string]int{}
	for _, event := range events.Events {
		if event.IssueID == v.ID {
			counts[event.Kind]++
		}
	}
	if counts["issue.updated"] != 2 || counts["issue.leased"] != 2 || counts["issue.released"] != 1 {
		t.Fatal("lease events masquerade as edits", counts)
	}
}

func TestIssueLeaseMappingsRemainWithinReaderScope(t *testing.T) {
	p := people(t)
	v := createTask(t, p, "origin", "scoped mappings")
	err := p.state.ChangeIssueLock(t.Context(), stateport.Action{Actor: "holder"}, stateport.IssueLockRequest{ID: v.ID, Owner: "holder", Agent: "lane", SessionRef: "private-session", Repos: []string{"private/team/secret"}, Branches: []string{"private/team/secret:work"}})
	if err != nil {
		t.Fatal(err)
	}
	got := leaseRead(t, p, workerCaller(), v.ID)
	checkHiddenLeaseMappings(t, got.Lock)
	append, err := p.f.s.PrepareIssueAppend(t.Context(), workerCaller(), apicontract.IssueAppendArgs{ID: v.ID, Text: "coordinator note"})
	note, err := execute(t.Context(), append, err)
	if err != nil {
		t.Fatal(err)
	}
	checkHiddenLeaseMappings(t, note.Issue.Lock)
	admin := leaseRead(t, p, adminCaller(), v.ID)
	if len(admin.Lock.Repos) != 1 || len(admin.Lock.Branches) != 1 || admin.Lock.SessionRef != "" {
		t.Fatal("mapping redaction changed durable state", admin.Lock)
	}
}

func checkHiddenLeaseMappings(t *testing.T, lock *model.IssueLock) {
	t.Helper()
	if lock == nil || len(lock.Repos) != 0 || len(lock.Branches) != 0 || lock.SessionRef != "" {
		t.Fatal("private lease mappings disclosed", lock)
	}
}

func TestIssueLeaseMappingsCaptureAuthorizedInput(t *testing.T) {
	p := people(t)
	v := createTask(t, p, "origin", "mapping snapshot")
	q := apicontract.IssueLockArgs{ID: v.ID, Agent: "lane", Repos: []string{repository}, Branches: []string{repository + ":topic"}}
	call, err := p.f.s.PrepareIssueLock(t.Context(), workerCaller(), q)
	q.Repos[0] = "private/team/secret"
	q.Branches[0] = "private/team/secret:work"
	_, err = execute(t.Context(), call, err)
	if err != nil {
		t.Fatal(err)
	}
	stored, err := p.state.Issue(t.Context(), v.ID)
	if err != nil || stored.Lock.Repos[0] != repository || stored.Lock.Branches[0] != repository+":topic" {
		t.Fatal("approved mapping changed after preparation", stored.Lock, err)
	}
}

func TestIssueLeaseSameLabelsCannotCrossIdentity(t *testing.T) {
	for _, real := range []bool{false, true} {
		t.Run(map[bool]string{false: "fake", true: "store"}[real], func(t *testing.T) {
			p := people(t)
			if !real {
				p.f.c.People.Issues = p.f.store.native
				p.f.restart(t)
			}
			v := createTask(t, p, "origin", "owner boundary")
			holder := workerCaller()
			leaseClaim(t, p, holder, apicontract.IssueLockArgs{ID: v.ID, Agent: "lane", Host: "node"})
			intruder := holder
			intruder.Actor.Identity = "intruder"
			intruder.Actor.Fingerprint = "intruder-key"
			p.f.store.Actors[intruder.Actor.Fingerprint] = intruder.Actor
			p.f.store.Policies[intruder.Actor.Fingerprint] = p.f.store.Policies[holder.Actor.Fingerprint]
			for _, release := range []bool{false, true} {
				call, err := p.f.s.PrepareIssueLock(t.Context(), intruder, apicontract.IssueLockArgs{ID: v.ID, Agent: "lane", Host: "node", Release: release})
				_, err = execute(t.Context(), call, err)
				requireCode(t, err, publicerr.Conflict)
			}
			call, err := p.f.s.PrepareIssueUpdate(t.Context(), intruder, apicontract.IssueUpdateArgs{ID: v.ID, Agent: "lane", Host: "node", WorkStatus: new("")})
			_, err = execute(t.Context(), call, err)
			requireCode(t, err, publicerr.Conflict)
			before := leaseRead(t, p, holder, v.ID)
			p.f.offset.Add(int64(time.Minute))
			note, err := p.f.s.PrepareIssueAppend(t.Context(), intruder, apicontract.IssueAppendArgs{ID: v.ID, Agent: "lane", Host: "node", Text: "review"})
			_, err = execute(t.Context(), note, err)
			if err != nil {
				t.Fatal(err)
			}
			after := leaseRead(t, p, holder, v.ID)
			if !after.Lock.ExpiresAt.Equal(before.Lock.ExpiresAt) || after.Lock.Owner != holder.Actor.Identity {
				t.Fatal("foreign note renewed or replaced holder", after.Lock)
			}
			leaseClaim(t, p, adminCaller(), apicontract.IssueLockArgs{ID: v.ID, Agent: "lane", Host: "node", Takeover: true, Reason: "owner intervention"})
		})
	}
}
