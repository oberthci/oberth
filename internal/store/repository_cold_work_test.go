package store

import (
	"strings"
	"testing"
)

func TestRepositoryRetentionStreamsSelectedPayloads(t *testing.T) {
	s, repos := groupListCostStore(t)
	page, args := runListSelection(repositoryListCostFilter(repos), 0)
	rows, err := s.readers.QueryContext(t.Context(), "EXPLAIN QUERY PLAN "+runRepositoryHistoryQuery(page, true), args...)
	requireOK(t, err)
	defer func() { requireOK(t, rows.Close()) }()
	streamed := false
	for rows.Next() {
		var id, parent, unused int
		var detail string
		requireOK(t, rows.Scan(&id, &parent, &unused, &detail))
		if detail == "CO-ROUTINE selected" {
			streamed = true
		}
		if strings.Contains(detail, "MATERIALIZE selected") {
			t.Error("retention copies wide raw admissions into a second temporary table")
		}
	}
	requireOK(t, rows.Err())
	if !streamed {
		t.Error("selected payloads must stream into the retained projection")
	}
}
