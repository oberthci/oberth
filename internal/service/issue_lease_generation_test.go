package service_test

import (
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
)

func TestIssueLeaseNewGenerationDoesNotRenewOldSet(t *testing.T) {
	for _, real := range []bool{false, true} {
		t.Run(map[bool]string{false: "fake", true: "store"}[real], func(t *testing.T) {
			p := people(t)
			if !real {
				p.f.c.People.Issues = p.f.store.native
				p.f.restart(t)
			}
			old := createTask(t, p, "origin", "old")
			fresh := createTask(t, p, "origin", "fresh")
			holder := workerCaller()
			holder.LeaseSession = "ended-generation"
			leaseClaim(t, p, holder, apicontract.IssueLockArgs{ID: old.ID, Agent: "lane", Host: "node"})
			p.f.offset.Add(int64(model.IssueLeaseDuration + time.Minute))
			holder.LeaseSession = "fresh-generation"
			leaseClaim(t, p, holder, apicontract.IssueLockArgs{ID: fresh.ID, Agent: "lane", Host: "node"})
			if got := leaseRead(t, p, holder, old.ID); got.Lock != nil {
				t.Fatal("fresh claim renewed ended generation", got)
			}
			update, err := p.f.s.PrepareIssueUpdate(t.Context(), holder, apicontract.IssueUpdateArgs{ID: old.ID, Agent: "lane", Host: "node", Body: new("edit without reacquisition")})
			_, err = execute(t.Context(), update, err)
			if err != nil {
				t.Fatal(err)
			}
			if got := leaseRead(t, p, holder, old.ID); got.Lock != nil {
				t.Fatal("fresh generation's edit revived old lease", got)
			}
		})
	}
}
