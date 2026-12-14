package service_test

import (
	"encoding/json"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestIssueLockDisplayRoundTripAndAuthority(t *testing.T) {
	t.Parallel()
	for _, real := range []bool{false, true} {
		t.Run(fmt.Sprint(real), func(t *testing.T) {
			t.Parallel()
			p := people(t)
			if !real {
				p.f.c.People.Issues = p.f.store.native
				p.f.restart(t)
			}
			v := createTask(t, p, "origin", "body")
			q := apicontract.IssueLockArgs{ID: v.ID, Host: "node-1", Account: "al*@ex*.com"}
			lock := claimWithDisplay(t, p, q)
			assertIssueDisplayReads(t, p, v, lock)
			assertIssueDisplayAuthority(t, p, q)
			p.f.offset.Add(int64(time.Minute))
			q.Account = "abc*yz@ex*.com"
			renewed := claimWithDisplay(t, p, q)
			if !renewed.ExpiresAt.After(lock.ExpiresAt) {
				t.Fatal("display-only renewal did not extend the lock", renewed)
			}
			assertIssueDisplayReads(t, p, v, renewed)
		})
	}
}

func claimWithDisplay(t *testing.T, p *peopleFixture, q apicontract.IssueLockArgs) model.IssueLock {
	t.Helper()
	caller := workerCaller()
	caller.AgentVendor = "claude"
	call, err := p.f.s.PrepareIssueLock(t.Context(), caller, q)
	lock, err := execute(t.Context(), call, err)
	if err != nil || lock.Owner != workerCaller().Actor.Identity || lock.Vendor != "claude" || lock.Host != q.Host || lock.Account != q.Account || lock.ExpiresAt.Sub(p.f.c.Now()) != time.Hour {
		t.Fatal("claim display or authority", lock, err)
	}
	return lock
}

func assertIssueDisplayReads(t *testing.T, p *peopleFixture, before model.Issue, lock model.IssueLock) {
	t.Helper()
	read, err := p.f.s.PrepareIssueGet(t.Context(), workerCaller(), apicontract.IssueGetArgs{ID: before.ID})
	got, err := execute(t.Context(), read, err)
	if err != nil || got.Lock == nil || !reflect.DeepEqual(*got.Lock, lock) || got.Revision != before.Revision || !got.UpdatedAt.Equal(before.UpdatedAt) {
		t.Fatal("get lost display or changed issue", got, err)
	}
	list, err := p.f.s.PrepareIssueList(t.Context(), workerCaller(), apicontract.IssueListArgs{})
	page, err := execute(t.Context(), list, err)
	if err != nil || len(page.Issues) != 1 || page.Issues[0].Lock == nil || !reflect.DeepEqual(*page.Issues[0].Lock, lock) || page.Agents.Count != 1 || page.Agents.ByVendor[lock.Vendor] != 1 {
		t.Fatal("list lost display", page, err)
	}
}

func assertIssueDisplayAuthority(t *testing.T, p *peopleFixture, q apicontract.IssueLockArgs) {
	t.Helper()
	// Copying every display field cannot impersonate the lock's owner.
	call, err := p.f.s.PrepareIssueLock(t.Context(), adminCaller(), q)
	_, err = execute(t.Context(), call, err)
	requireCode(t, err, publicerr.Conflict)
	update, err := p.f.s.PrepareIssueUpdate(t.Context(), adminCaller(), apicontract.IssueUpdateArgs{ID: q.ID, WorkStatus: new("")})
	_, err = execute(t.Context(), update, err)
	requireCode(t, err, publicerr.Conflict)
	// Claiming an administrator-looking host/vendor still grants no scope.
	registerIssueUpstream(t, p, "private")
	hidden := createTask(t, p, "private", "private")
	q.ID, q.Host = hidden.ID, adminCaller().Actor.Identity
	call, err = p.f.s.PrepareIssueLock(t.Context(), workerCaller(), q)
	_, err = execute(t.Context(), call, err)
	requireCode(t, err, publicerr.NotFound)
}

func TestIssueLockRefusesUnmaskedAccountBeforeStorage(t *testing.T) {
	t.Parallel()
	for _, real := range []bool{false, true} {
		t.Run(fmt.Sprint(real), func(t *testing.T) {
			t.Parallel()
			p := people(t)
			if !real {
				p.f.c.People.Issues = p.f.store.native
				p.f.restart(t)
			}
			v := createTask(t, p, "origin", "body")
			for _, account := range []string{"alice@example.com", "alice@ex*.com", "alice*@ex*.com"} {
				call, err := p.f.s.PrepareIssueLock(t.Context(), workerCaller(), apicontract.IssueLockArgs{ID: v.ID, Account: account})
				_, err = execute(t.Context(), call, err)
				requireCode(t, err, publicerr.InvalidInput)
				// The durable port also rejects malformed display values before audit.
				err = p.f.c.People.Issues.ChangeIssueLock(t.Context(), stateport.Action{Actor: "operator"}, stateport.IssueLockRequest{ID: v.ID, Owner: "operator", Display: model.IssueLockDisplay{Account: account}})
				requireCode(t, err, publicerr.InvalidInput)
			}
			read, err := p.f.s.PrepareIssueGet(t.Context(), workerCaller(), apicontract.IssueGetArgs{ID: v.ID})
			got, err := execute(t.Context(), read, err)
			if err != nil || got.Lock != nil || got.Revision != v.Revision {
				t.Fatal("invalid mask changed issue", got, err)
			}
		})
	}
}

func TestIssueDeclaredVendorRoundTrip(t *testing.T) {
	t.Parallel()
	for _, real := range []bool{false, true} {
		for _, vendor := range []string{"claude", "chatgpt", "gemini", "other"} {
			t.Run(fmt.Sprint(real)+"/"+vendor, func(t *testing.T) {
				t.Parallel()
				checkIssueDeclaredVendorRoundTrip(t, real, vendor)
			})
		}
	}
}

func checkIssueDeclaredVendorRoundTrip(t *testing.T, real bool, vendor string) {
	t.Helper()
	p := people(t)
	if !real {
		p.f.c.People.Issues = p.f.store.native
		p.f.restart(t)
	}
	v := createTask(t, p, "origin", "body")
	caller := workerCaller()
	caller.AgentVendor = "claude"
	var q apicontract.IssueLockArgs
	if err := json.Unmarshal([]byte(fmt.Sprintf(`{"id":%d,"vendor":%q,"agent":"lane","host":"node"}`, v.ID, vendor)), &q); err != nil {
		t.Fatal(err)
	}
	call, err := p.f.s.PrepareIssueLock(t.Context(), caller, q)
	lock, err := execute(t.Context(), call, err)
	if err != nil || lock.Vendor != vendor {
		t.Fatalf("declared vendor lost to transport: %+v %v", lock, err)
	}
	assertIssueDisplayReads(t, p, v, lock)
	read := checkIssueDeclaredVendorUpdate(t, p, caller, v)
	if real {
		restartSecretDatabase(t, p)
		assertIssueDisplayReads(t, p, read, *read.Lock)
	}
}

func checkIssueDeclaredVendorUpdate(t *testing.T, p *peopleFixture, caller apicontract.Caller, v model.Issue) model.Issue {
	t.Helper()
	// Update the same lease without advancing time or changing authored facts.
	var update apicontract.IssueUpdateArgs
	if err := json.Unmarshal([]byte(fmt.Sprintf(`{"id":%d,"vendor":"gemini","agent":"lane","host":"node"}`, v.ID)), &update); err != nil {
		t.Fatal(err)
	}
	edit, err := p.f.s.PrepareIssueUpdate(t.Context(), caller, update)
	result, err := execute(t.Context(), edit, err)
	if err != nil || result.Issue.Lock.Vendor != "gemini" || result.Issue.Revision != v.Revision {
		t.Fatalf("vendor-only update: %+v %v", result, err)
	}
	// A later ordinary update must retain the declaration.
	update = apicontract.IssueUpdateArgs{ID: v.ID, Agent: "lane", Host: "node", Title: new("updated")}
	edit, err = p.f.s.PrepareIssueUpdate(t.Context(), caller, update)
	result, err = execute(t.Context(), edit, err)
	if err != nil || result.Issue.Lock.Vendor != "gemini" {
		t.Fatalf("ordinary update replaced declaration: %+v %v", result, err)
	}
	read := leaseRead(t, p, caller, v.ID)
	if read.Lock == nil || read.Lock.Vendor != "gemini" {
		t.Fatalf("vendor update not persisted: %+v", read)
	}
	assertIssueDisplayReads(t, p, read, *read.Lock)
	return read
}

func TestIssueDeclaredVendorRejectsUnknown(t *testing.T) {
	p := people(t)
	v := createTask(t, p, "origin", "body")
	for _, vendor := range []string{"codex", "Claude", "admin", "claude ", "unknown"} {
		raw := []byte(fmt.Sprintf(`{"id":%d,"vendor":%q}`, v.ID, vendor))
		var lock apicontract.IssueLockArgs
		if err := json.Unmarshal(raw, &lock); err != nil {
			t.Fatal(err)
		}
		_, err := p.f.s.PrepareIssueLock(t.Context(), workerCaller(), lock)
		requireCode(t, err, publicerr.InvalidInput)
		var update apicontract.IssueUpdateArgs
		if err := json.Unmarshal(raw, &update); err != nil {
			t.Fatal(err)
		}
		_, err = p.f.s.PrepareIssueUpdate(t.Context(), workerCaller(), update)
		requireCode(t, err, publicerr.InvalidInput)
	}
}

func TestIssueDeclaredVendorKeepsHolderBoundary(t *testing.T) {
	for _, real := range []bool{false, true} {
		t.Run(fmt.Sprint(real), func(t *testing.T) { checkIssueDeclaredVendorHolderBoundary(t, real) })
	}
}

func checkIssueDeclaredVendorHolderBoundary(t *testing.T, real bool) {
	t.Helper()

	p := people(t)
	if !real {
		p.f.c.People.Issues = p.f.store.native
		p.f.restart(t)
	}
	v := createTask(t, p, "origin", "body")
	holder := workerCaller()
	holder.AgentVendor = "claude"
	holder.LeaseSession = "original"
	leaseClaim(t, p, holder, apicontract.IssueLockArgs{ID: v.ID, Agent: "lane", Host: "node"})
	// Reasoned administrators may edit content without changing another session's display.
	admin := adminCaller()
	var update apicontract.IssueUpdateArgs
	if err := json.Unmarshal([]byte(fmt.Sprintf(`{"id":%d,"vendor":"gemini","agent":"lane","host":"node","title":"reviewed","reason":"review"}`, v.ID)), &update); err != nil {
		t.Fatal(err)
	}
	call, err := p.f.s.PrepareIssueUpdate(t.Context(), admin, update)
	_, err = execute(t.Context(), call, err)
	if err != nil {
		t.Fatal(err)
	}
	read := leaseRead(t, p, holder, v.ID)
	if read.Lock == nil || read.Lock.Vendor != "claude" || read.Lock.Owner != holder.Actor.Identity {
		t.Fatal("display changed holder boundary", read)
	}
	holder.LeaseSession = "new-generation"
	call, err = p.f.s.PrepareIssueUpdate(t.Context(), holder, update)
	_, err = execute(t.Context(), call, err)
	if err != nil {
		t.Fatal(err)
	}
	read = leaseRead(t, p, holder, v.ID)
	if read.Lock == nil || read.Lock.Vendor != "claude" {
		t.Fatal("another generation changed vendor", read)
	}
	unclaimed := createTask(t, p, "origin", "body")
	update.ID = unclaimed.ID
	call, err = p.f.s.PrepareIssueUpdate(t.Context(), holder, update)
	_, err = execute(t.Context(), call, err)
	if err != nil {
		t.Fatal(err)
	}
	if read = leaseRead(t, p, holder, unclaimed.ID); read.Lock != nil {
		t.Fatal("display declaration acquired a lease", read)
	}
}
