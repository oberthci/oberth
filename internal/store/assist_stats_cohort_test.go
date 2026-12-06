package store

import (
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/stateport"
)

func TestAssistStatsRunCapIncludesOnlyNewestAssistedRuns(t *testing.T) {
	s, r := statsFixture(t)
	now := testOptions().Clock()
	cloneStatsRuns(t, s, r.ID, statsCloneBatch{999, now.Add(-time.Minute)})
	cloneStatsRuns(t, s, r.ID, statsCloneBatch{1001, now})
	// The second batch is unassisted and newer than every assisted run.
	_, err := s.writer.ExecContext(t.Context(), `UPDATE runs SET origin='{}' WHERE id LIKE 'clone-1001-%'`)
	requireOK(t, err)
	q := stateport.AssistStatsFilter{Since: r.CreatedAt.Add(-time.Hour), Until: now.Add(time.Hour)}
	got, err := s.AssistStats(t.Context(), q)
	requireOK(t, err)
	if !got.Partial || got.Totals.HoldsOffered != 5 || got.CoveredThrough == nil || !got.CoveredThrough.Equal(*r.StartedAt) {
		t.Fatal("exact run cap, assisted SQL filter or coverage lost", got)
	}
	cloneStatsRuns(t, s, r.ID, statsCloneBatch{1, now.Add(-time.Minute)})
	got, err = s.AssistStats(t.Context(), q)
	requireOK(t, err)
	if !got.Partial || got.Totals.HoldsOffered != 0 || got.CoveredThrough == nil || !got.CoveredThrough.Equal(now.Add(-time.Minute)) || got.RefusalsSince != nil {
		t.Fatal("oldest run retained or out-of-cohort refusal scanned", got)
	}
}

type statsCloneBatch struct {
	count int
	at    time.Time
}

func cloneStatsRuns(t *testing.T, s *Store, id string, batch statsCloneBatch) {
	count, at := batch.count, batch.at
	t.Helper()
	_, err := s.writer.ExecContext(t.Context(), `WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i<?)
 INSERT INTO runs(id,repo_id,ref,status,release,origin,summary,admission,step_count,steps_planned_exact,steps_pending)
 SELECT printf('clone-%d-%d',?,i),repo_id,ref,status,release,json_set(origin,'$.workflow_uid',printf('native-%d-%d',?,i),'$.assist_requested',json(?)),
 json_set(summary,'$.id',printf('clone-%d-%d',?,i),'$.started_at',?,'$.created_at',?),admission,step_count,steps_planned_exact,steps_pending FROM runs,n WHERE id=?`, count, count, count, encode(true), count, at.Format(timestampFormat), at.Format(timestampFormat), id)
	requireOK(t, err)
}

func TestAssistStatsNodeBudgetOnlyLoadsCycleNodes(t *testing.T) {
	s, r := statsFixture(t)
	at := testOptions().Clock().Add(-time.Hour)
	cloneStatsRuns(t, s, r.ID, statsCloneBatch{30, at})
	_, err := s.writer.ExecContext(t.Context(), `INSERT INTO assist_cycles(run_id,seq,step,actor,native_uid,node_id,pod_uid,hold_generation,started_at,finished_at,outcome)
 SELECT id,1,'build','operator',json_extract(origin,'$.workflow_uid'),'build','pod-build',1,?,?,'expired' FROM runs WHERE id LIKE 'clone-30-%'`, at.Format(timestampFormat), at.Format(timestampFormat))
	requireOK(t, err)
	_, err = s.writer.ExecContext(t.Context(), `WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i<50)
 INSERT INTO nodes SELECT id,printf('extra-%d',i),'extra',0,json_object('NodeID',printf('extra-%d',i),'Path','extra','Status','passed'),1 FROM runs,n WHERE id LIKE 'clone-30-%'`)
	requireOK(t, err)
	_, err = s.writer.ExecContext(t.Context(), `INSERT INTO nodes SELECT id,'build','build',0,'{"NodeID":"build","Path":"build","Status":"failed"}',1 FROM runs WHERE id LIKE 'clone-30-%'`)
	requireOK(t, err)
	tx, err := s.readers.BeginTx(t.Context(), nil)
	requireOK(t, err)
	defer func() { requireOK(t, tx.Rollback()) }()
	facts, capped, err := statsRuns(t.Context(), tx, stateport.AssistStatsFilter{Since: r.CreatedAt.Add(-time.Hour), Until: testOptions().Clock()})
	requireOK(t, err)
	partial, err := statsChildren(t.Context(), tx, facts)
	requireOK(t, err)
	nodes := 0
	for _, f := range facts {
		nodes += len(f.Nodes)
	}
	if capped || partial || nodes != 32 {
		t.Fatal("unrelated nodes consumed bounded cohort", capped, partial, nodes)
	}
}

func TestAssistStatsFailedArmedStepBeforePickupIsUnknown(t *testing.T) {
	s, r := assistFixture(t)
	_, err := s.writer.ExecContext(t.Context(), `UPDATE runs SET admission=json_set(admission,'$.plan.entries',json('[{"plan_path":"build","hold_armed":true}]')) WHERE id=?`, r.ID)
	requireOK(t, err)
	_, err = s.writer.ExecContext(t.Context(), `INSERT INTO native_steps VALUES(?,?)`, r.ID, `[{"plan_path":"build","status":"failed"}]`)
	requireOK(t, err)
	got, err := s.AssistStats(t.Context(), stateport.AssistStatsFilter{Since: r.CreatedAt.Add(-time.Hour), Until: r.CreatedAt.Add(time.Hour)})
	requireOK(t, err)
	if got.Totals.AssistedFailedRuns != 1 || got.Totals.FailedStepsWithoutRecordedHold != 1 || got.Totals.HoldsNotOffered != 0 || got.Totals.ExpiredHolds != 0 {
		t.Fatal("durable pre-pickup failure misclassified", got)
	}
}
