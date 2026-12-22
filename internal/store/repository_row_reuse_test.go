package store

import (
	"reflect"
	"strings"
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

func TestRepositoryRetentionLoadsEachAdmissionOnce(t *testing.T) {
	s, repos := groupListCostStore(t)
	page, args := runListSelection(repositoryListCostFilter(repos), 0)
	query := runRepositoryHistoryQuery(page, true)
	// Observe each consumption of the durable admission; SQLite may flatten the
	// instrumented source, but the retained projection must load it just once.
	source := `FROM page CROSS JOIN runs ON runs.sequence=page.page_sequence`
	observed := `FROM page CROSS JOIN (SELECT ` + historyPayloadColumns + `,status,
 CASE WHEN oberth_test_holdsql_visit(sequence) THEN admission END AS admission FROM runs) AS runs ON runs.sequence=page.page_sequence`
	query = strings.Replace(query, source, observed, 1)
	holdSQLVisits.Store(0)
	rows, _, _ := holdSQLWork(t, s, query, args)
	if visits := holdSQLVisits.Load(); rows != len(repos) || visits != int64(rows) {
		t.Fatalf("repository retention rows=%d admission loads=%d; want one per row", rows, visits)
	}
}
