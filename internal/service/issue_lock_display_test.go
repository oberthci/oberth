package service_test

import (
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
	if err != nil || len(page.Issues) != 1 || page.Issues[0].Lock == nil || !reflect.DeepEqual(*page.Issues[0].Lock, lock) {
		t.Fatal("list lost display", page, err)
	}
}

func assertIssueDisplayAuthority(t *testing.T, p *peopleFixture, q apicontract.IssueLockArgs) {
	t.Helper()
	// Copying every display field cannot impersonate the lock's owner.
	call, err := p.f.s.PrepareIssueLock(t.Context(), adminCaller(), q)
	_, err = execute(t.Context(), call, err)
	requireCode(t, err, publicerr.Conflict)
	update, err := p.f.s.PrepareIssueUpdate(t.Context(), adminCaller(), apicontract.IssueUpdateArgs{ID: q.ID, WorkStatus: new("active")})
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
