package service_test

import (
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"testing"
	"time"
)

type openLeaseBridge struct{}

func (openLeaseBridge) Ended(string) *time.Time { return nil }
func TestIssueLeaseReleasedBridgeCannotRevive(t *testing.T) {
	t.Parallel()
	for _, real := range []bool{false, true} {
		t.Run(map[bool]string{false: "fake", true: "store"}[real], func(t *testing.T) {
			t.Parallel()
			for _, operation := range []string{"review", "waiting", "break", "holder-close"} {
				t.Run(operation, func(t *testing.T) {
					t.Parallel()
					checkReleasedBridge(t, real, operation)
				})
			}
		})
	}
}

func checkReleasedBridge(t *testing.T, real bool, operation string) {
	t.Helper()
	p := people(t)
	if !real {
		p.f.c.People.Issues = p.f.store.native
		p.f.restart(t)
	}
	holder := workerCaller()
	holder.LeaseSession = "open-bridge"
	v := createTask(t, p, "origin", operation)
	leaseClaim(t, p, holder, apicontract.IssueLockArgs{ID: v.ID, Agent: "lane", Host: "node"})
	leaseStatus(t, p, holder, apicontract.IssueUpdateArgs{ID: v.ID, Agent: "lane", Host: "node", WorkStatus: new("")})
	(coordinatorLeaseCase{p: p, holder: holder, v: v}).release(t, operation)
	ctx := stateport.WithSessionEnds(t.Context(), openLeaseBridge{})
	call, err := p.f.s.PrepareIssueList(ctx, holder, apicontract.IssueListArgs{State: "all", Working: true, Workspace: true})
	page, err := execute(ctx, call, err)
	if err != nil || page.Total != 0 || page.Counts.Working != 0 {
		t.Fatal("released bridge returned working work", page, err)
	}
	get, err := p.f.s.PrepareIssueGet(ctx, holder, apicontract.IssueGetArgs{ID: v.ID})
	after, err := execute(ctx, get, err)
	if err != nil || after.Lock != nil || after.LastWorker == nil || after.LastWorker.EndedAt == nil {
		t.Fatal("released bridge lost its recorded end", after, err)
	}
	if operation != "holder-close" {
		leaseStatus(t, p, adminCaller(), apicontract.IssueUpdateArgs{ID: v.ID, WorkStatus: new(string(model.IssueWorkStatus("")))})
	}
}
