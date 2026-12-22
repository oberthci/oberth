package store

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/stateport"
)

func TestRunTodayPopulationSnapshot(t *testing.T) {
	s := testStore(t)
	seedUncachedRunList(t, s, 6)
	day := time.Date(2026, 11, 16, 0, 0, 0, 0, time.UTC)
	_, err := s.writer.ExecContext(t.Context(), `UPDATE runs SET status=CASE sequence WHEN 1 THEN 'failed' WHEN 2 THEN 'failed' WHEN 3 THEN 'passed' WHEN 4 THEN 'cancelled' WHEN 5 THEN 'running' ELSE 'queued' END,
 summary=json_set(summary,'$.status',CASE sequence WHEN 1 THEN 'failed' WHEN 2 THEN 'failed' WHEN 3 THEN 'passed' WHEN 4 THEN 'cancelled' WHEN 5 THEN 'running' ELSE 'queued' END,'$.created_at',?,'$.finished_at',CASE sequence WHEN 1 THEN ? WHEN 2 THEN ? WHEN 3 THEN ? WHEN 4 THEN ? ELSE NULL END)`, day.Add(-time.Hour).Format(time.RFC3339Nano), day.Format(time.RFC3339Nano), day.Add(-time.Nanosecond).Format(time.RFC3339Nano), day.Format(time.RFC3339Nano), day.Format(time.RFC3339Nano))
	requireOK(t, err)
	for _, aggregate := range []bool{false, true} {
		for _, words := range []string{"", "run-"} {
			f := stateport.RunListFilter{RunFilter: stateport.RunFilter{Limit: 1}, View: "failed-today", TodaySince: day, Words: words}
			read := runListRead{filter: f, observe: func(stateport.Run) bool { return false }}
			if aggregate {
				cutoff := day.Add(-time.Hour)
				read.holdSince = &cutoff
			}
			page, err := s.readRunList(t.Context(), read)
			requireOK(t, err)
			if runTodayPopulation(t, page.Counts) != 5 || page.Total != 1 || page.Counts.Views["failed-today"] != 1 {
				t.Fatalf("aggregate=%t words=%q daily counts=%s total=%d", aggregate, words, encode(page.Counts), page.Total)
			}
		}
	}
}

func runTodayPopulation(t *testing.T, counts stateport.RunListCounts) int {
	t.Helper()
	raw, err := json.Marshal(counts)
	requireOK(t, err)
	var count struct {
		Today *int `json:"today"`
	}
	requireOK(t, json.Unmarshal(raw, &count))
	if count.Today == nil {
		return -1
	}
	return *count.Today
}
