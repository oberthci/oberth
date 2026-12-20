package store

import (
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/stateport"
)

func TestAssistStatsStartCoverage(t *testing.T) {
	s, r := statsFixture(t)
	now := testOptions().Clock()
	start := now.Add(-2 * time.Hour)
	earlier := now.Add(-4 * time.Hour)
	_, err := s.writer.ExecContext(t.Context(), "UPDATE runs SET summary=json_set(summary,'$.created_at',?,'$.started_at',?) WHERE id=?", earlier.Format(timestampFormat), start.Format(timestampFormat), r.ID)
	requireOK(t, err)
	q := stateport.AssistStatsFilter{RunID: r.ID, Since: start, Until: now, Repositories: []string{r.Repo}}
	got, err := s.AssistStats(t.Context(), q)
	requireOK(t, err)
	t.Logf("run start=%v created=%v Since=%v CoveredThrough=%v offered=%d", start, earlier, got.Since, got.CoveredThrough, got.Totals.HoldsOffered)
	if got.Totals.HoldsOffered != 5 || got.CoveredThrough == nil || !got.CoveredThrough.Equal(start) {
		t.Error("wrong boundary for run selected by start")
	}
}

func TestAssistStatsPartialUsesStartOrder(t *testing.T) {
	s, r := statsFixture(t)
	now := testOptions().Clock()
	cloneStatsRuns(t, s, r.ID, statsCloneBatch{2, now.Add(-2 * time.Hour)})
	_, err := s.writer.ExecContext(t.Context(), "UPDATE runs SET summary=json_set(summary,'$.started_at',?) WHERE id='clone-2-1'", now.Add(-time.Hour).Format(timestampFormat))
	requireOK(t, err)
	_, err = s.writer.ExecContext(t.Context(), `WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i<1001)
 INSERT INTO audit(actor,action,resource_type,resource_id,details,created_at,previous,hash)
 SELECT 'operator','run.assist','run','clone-2-1','{}',?,'','' FROM n`, now.Format(timestampFormat))
	requireOK(t, err)
	var seq int64
	requireOK(t, s.readers.QueryRowContext(t.Context(), "SELECT sequence FROM runs WHERE id='clone-2-2'").Scan(&seq))
	q := stateport.AssistStatsFilter{Since: now.Add(-3 * time.Hour), Until: now, Repositories: []string{r.Repo}}
	got, err := s.AssistStats(t.Context(), q)
	requireOK(t, err)
	t.Logf("newest start hits per-run cap, older start sequence=%d, partial=%t, reason=%q, loaded=%d, covered sequence=%d", seq, got.Partial, got.PartialReason, got.Totals.WindowRunCount, got.CoveredSequence)
	if !got.Partial || got.CoveredSequence != 0 || got.Totals.WindowRunCount != 0 {
		t.Error("partial start window processed the older start before the newer start")
	}
}
