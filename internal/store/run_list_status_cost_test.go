package store

import (
	"testing"

	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestRunListStatusNamesDoNotReadHistoryPayloads(t *testing.T) {
	s := testStore(t)
	seedUncachedRunList(t, s, 861)
	for _, status := range []string{"failed", "passed", "running", "queued", "cancelled"} {
		t.Run(status, func(t *testing.T) {
			f := stateport.RunListFilter{RunFilter: stateport.RunFilter{Status: stepmodel.RunStatus(status), Limit: 50}}
			for _, tc := range []struct{ column, index string }{{facetActor, "run_list_agents"}, {"runs.patch_actors", "run_patch_actors"}} {
				t.Run(tc.index, func(t *testing.T) {
					q, args := runListFacetNamesQuery(f, tc.column, tc.index, false)
					query := "SELECT " + q + " FROM repositories"
					old, oldArgs := runListNamesQuery(f.RunFilter, tc.column, tc.index)
					if encode(runListSQLBytes(t, s, query, args)) != encode(runListSQLBytes(t, s, "SELECT "+old+" FROM repositories", oldArgs)) {
						t.Fatal("status suggestions changed")
					}
					assertRunNamesIndexOnly(t, s, query, args)
				})
			}
		})
	}
}
