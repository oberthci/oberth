package app_test

import (
	"encoding/json"
	"strings"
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
			prepared := lease.ID
			if merge {
				prepared = ""
			}
			assertPublicationLeaseAudits(t, f, id, prepared)
		})
	}
}

// Every publication record has no request lease except a prepare made by the
// request. Bind appears only when prepare left the predecessor unknown.
func assertPublicationLeaseAudits(t *testing.T, f *movingFixture, id, prepared string) {
	t.Helper()
	want := map[string]bool{"publication.prepare": true, "publication.attempt": true, "publication.settle": true}
	rows, _, err := f.db.Audit(t.Context(), 0, 200)
	landedOK(t, err)
	for _, row := range rows {
		if row.ResourceID != id || !strings.HasPrefix(row.Action, "publication.") {
			continue
		}
		expected := ""
		if row.Action == "publication.prepare" {
			expected = prepared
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
