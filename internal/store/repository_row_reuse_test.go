package store

import (
	"reflect"
	"testing"

	"github.com/oberthci/oberth/internal/stateport"
)

func TestRepositoryRowsReuseKeepsFreshInputs(t *testing.T) {
	s, repos := groupListCostStore(t)
	filter := repositoryListCostFilter(repos)
	for _, mutation := range []string{
		`UPDATE runs SET revision=revision+1 WHERE sequence=1`,
		`UPDATE runs SET summary=json_set(summary,'$.detail','changed'),steps_running=7 WHERE sequence=861`,
		`UPDATE runs SET origin=json_set(origin,'$.actor','changed') WHERE sequence=861`,
		`UPDATE runs SET admission=json_set(admission,'$.plan.entries[0].name','changed') WHERE sequence=861`,
		`UPDATE runs SET admission=CAST(admission AS BLOB) WHERE sequence=861`,
		`UPDATE runs SET admission=CAST(admission AS TEXT) WHERE sequence=861`,
		`UPDATE runs SET admission=json_set(admission,'$.source_bindings',json('[{"descriptor":{"kind":"main"},"export":{"$payload":"late-export"}}]')) WHERE sequence=861`,
		`INSERT INTO payloads(digest,value) VALUES('late-export','{"default_branch":{"ref":"refs/heads/late"}}')`,
	} {
		// Mix the two full-row producers: either may seed the existing row cache.
		_, err := s.Runs(t.Context(), stateport.RunFilter{Limit: 50})
		requireOK(t, err)
		_, err = s.Runs(t.Context(), filter)
		requireOK(t, err)
		_, err = s.writer.ExecContext(t.Context(), mutation)
		requireOK(t, err)
		got, err := s.Runs(t.Context(), filter)
		requireOK(t, err)
		page, args := runListSelection(filter, 0)
		want := differentialHistory(t, s, runHistoryQuery(page, false), args)
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("repository reuse stale after %s", mutation)
		}
	}
}
