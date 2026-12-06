package store

import (
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/stateport"
)

func TestAssistStatsCapsCyclesWithoutHistoryPageLimit(t *testing.T) {
	s, r := assistFixture(t)
	_, err := s.writer.ExecContext(t.Context(), `WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i<10001)
 INSERT INTO assist_cycles(run_id,seq,step,actor,native_uid,node_id,pod_uid,hold_generation,started_at,finished_at,outcome)
 SELECT ?,i,'build','operator',?,'build','pod-build',i,?,?,'expired' FROM n`, r.ID, r.Origin.NativeUID(), r.CreatedAt.Format(timestampFormat), r.CreatedAt.Format(timestampFormat))
	requireOK(t, err)
	got, err := s.AssistStats(t.Context(), stateport.AssistStatsFilter{Since: r.CreatedAt.Add(-time.Hour), Until: r.CreatedAt.Add(time.Hour)})
	requireOK(t, err)
	if !got.Partial || got.Totals.HoldsOffered != 0 || got.Totals.ExpiredHolds != 0 || got.CoveredThrough != nil || len(got.Repositories) != 0 {
		t.Fatal("partly loaded run contributed counts or coverage", got)
	}
}

func TestAssistStatsStartIsNotOrderedByRunSequence(t *testing.T) {
	s, r := statsFixture(t)
	now := testOptions().Clock()
	// An older accepted run starts later than the newer fixture run. Both
	// directions of a sequence/start-time bisection would lose a valid cohort.
	_, err := s.writer.ExecContext(t.Context(), `UPDATE runs SET summary=json_set(summary,'$.started_at',?,'$.created_at',?) WHERE id='seed'`, now.Add(-time.Minute).Format(timestampFormat), now.Add(-24*time.Hour).Format(timestampFormat))
	requireOK(t, err)
	got, err := s.AssistStats(t.Context(), stateport.AssistStatsFilter{Since: now.Add(-3 * time.Hour), Until: now, Repositories: []string{r.Repo}})
	requireOK(t, err)
	if got.Totals.HoldsOffered != 5 {
		t.Fatal("out-of-order start lost assisted cohort", got)
	}
}

func TestAssistStatsRepositoryBreakdownAndAuditCap(t *testing.T) {
	s, r := statsFixture(t)
	_, err := s.writer.ExecContext(t.Context(), `INSERT INTO repositories(upstream,name,canonical) VALUES('origin','second','origin/team/second')`)
	requireOK(t, err)
	_, err = s.writer.ExecContext(t.Context(), `INSERT INTO runs(id,repo_id,ref,status,release,origin,summary,admission,step_count,steps_planned_exact,steps_pending)
 SELECT 'second-run',(SELECT id FROM repositories WHERE canonical='origin/team/second'),ref,status,release,json_set(origin,'$.workflow_uid','second-native'),json_set(summary,'$.id','second-run','$.repo','origin/team/second'),admission,step_count,steps_planned_exact,steps_pending FROM runs WHERE id=?`, r.ID)
	requireOK(t, err)
	_, err = s.writer.ExecContext(t.Context(), `INSERT INTO assist_cycles(run_id,seq,step,actor,native_uid,node_id,pod_uid,hold_generation,started_at,finished_at,outcome)
 VALUES('second-run',1,'build','operator','second-native','build','pod-build',1,?,?,'expired')`, r.CreatedAt.Format(timestampFormat), r.CreatedAt.Format(timestampFormat))
	requireOK(t, err)
	q := stateport.AssistStatsFilter{Since: r.CreatedAt.Add(-time.Hour), Until: testOptions().Clock()}
	got, err := s.AssistStats(t.Context(), q)
	requireOK(t, err)
	if got.Totals.HoldsOffered != 6 || len(got.Repositories) != 2 || got.Repositories[0].Repo != r.Repo || got.Repositories[0].HoldsOffered != 5 || got.Repositories[1].HoldsOffered != 1 {
		t.Fatal("repository totals or ordering", got)
	}
	q.Repositories = []string{"origin/team/second"}
	got, err = s.AssistStats(t.Context(), q)
	requireOK(t, err)
	if got.Totals.HoldsOffered != 1 || got.RefusalsSince != nil {
		t.Fatal("repository filter leaked other facts", got)
	}
	_, err = s.writer.ExecContext(t.Context(), `WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i<10000)
 INSERT INTO audit(actor,action,resource_type,resource_id,details,created_at,previous,hash)
 SELECT 'operator','run.assist','run','second-run','{}',?,'','' FROM n`, testOptions().Clock().Format(timestampFormat))
	requireOK(t, err)
	got, err = s.AssistStats(t.Context(), q)
	requireOK(t, err)
	if !got.Partial {
		t.Fatal("audit cap was not disclosed")
	}
}
