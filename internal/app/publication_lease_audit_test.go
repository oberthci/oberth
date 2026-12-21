package app_test

import (
	"encoding/json"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestPublicationAuditDistinguishesRequestFromServerWork(t *testing.T) {
	t.Parallel()
	for _, merge := range []bool{false, true} {
		t.Run(map[bool]string{false: "fast-forward", true: "merge"}[merge], func(t *testing.T) {
			f := newMovingFixtureFrom(t, promotionGit(t, merge))
			f.branch(t, stepmodel.RunPassed)
			lease := model.AgentLeaseAttribution{ID: "promote-lease", Agent: "worker"}
			ctx := stateport.WithAgentLease(t.Context(), movingCaller().Actor.Identity, lease)
			call, err := f.svc.PreparePromote(ctx, movingCaller(), apicontract.PromoteArgs{Repo: request().Repository, SHA: f.git.Commit})
			landedOK(t, err)
			out, err := call(ctx)
			landedOK(t, err)
			if merge {
				f.finish(t, out.RunID, stepmodel.RunPassed)
			}
			id := "publication:" + out.ID
			landedOK(t, f.svc.Deliver(t.Context(), id))
			want := map[string]string{"publication.prepare": "", "publication.attempt": "", "publication.settle": ""}
			if merge {
				want["publication.bind"] = ""
			} else {
				want["publication.prepare"] = lease.ID
			}
			assertPublicationLeaseAudits(t, f, id, want)
		})
	}
}

func assertPublicationLeaseAudits(t *testing.T, f *movingFixture, id string, want map[string]string) {
	t.Helper()
	rows, _, err := f.db.Audit(t.Context(), 0, 200)
	landedOK(t, err)
	for _, row := range rows {
		expected, ok := want[row.Action]
		if !ok || row.ResourceID != id {
			continue
		}
		var details struct{ Lease model.AgentLeaseAttribution }
		landedOK(t, json.Unmarshal([]byte(row.Details), &details))
		if details.Lease.ID != expected || row.Actor != movingCaller().Actor.Identity {
			t.Fatalf("%s attribution = %v/%s, want lease %q and original actor", row.Action, details.Lease, row.Actor, expected)
		}
		delete(want, row.Action)
	}
	if len(want) != 0 {
		t.Fatal("missing publication audit actions", want)
	}
}
