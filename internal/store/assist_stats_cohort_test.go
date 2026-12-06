package store

import (
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestAssistStatsAuditBudgetCutsCohortAtIncompleteRun(t *testing.T) {
	for _, perRun := range []int{20, 30} {
		t.Run(fmt.Sprint(perRun), func(t *testing.T) {
			s, r := statsFixture(t)
			at := testOptions().Clock().Add(-time.Minute)
			cloneStatsRuns(t, s, r.ID, statsCloneBatch{50, at})
			_, err := s.writer.ExecContext(t.Context(), `UPDATE runs SET summary=json_set(summary,'$.started_at',
 strftime('%Y-%m-%dT%H:%M:%SZ',?,printf('-%d seconds',CAST(substr(id,10) AS INTEGER)))) WHERE id LIKE 'clone-50-%'`, at.Format(timestampFormat))
			requireOK(t, err)
			_, err = s.writer.ExecContext(t.Context(), `INSERT INTO assist_cycles(run_id,seq,step,actor,native_uid,node_id,pod_uid,hold_generation,started_at,finished_at,outcome)
 SELECT id,1,'build','operator',json_extract(origin,'$.workflow_uid'),'build','pod-build',1,?,?,'expired' FROM runs WHERE id LIKE 'clone-50-%'`, at.Format(timestampFormat), at.Format(timestampFormat))
			requireOK(t, err)
			_, err = s.writer.ExecContext(t.Context(), `WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i<?)
 INSERT INTO audit(actor,action,resource_type,resource_id,details,created_at,previous,hash)
 SELECT 'operator','run.assist','run',id,'{"RefusalReason":"newer refusal"}',?,'','' FROM runs,n WHERE id LIKE 'clone-50-%'`, perRun, at.Format(timestampFormat))
			requireOK(t, err)

			q := stateport.AssistStatsFilter{Since: r.CreatedAt.Add(-time.Hour), Until: testOptions().Clock()}
			got, err := s.AssistStats(t.Context(), q)
			requireOK(t, err)
			// Exactly filling a budget cannot prove the last run complete.
			kept := (stateport.AssistStatsRowCap - 1) / perRun
			droppedStart := at.Add(-time.Duration(kept+1) * time.Second)
			covered := droppedStart.Add(time.Second)
			if !got.Partial || !reflect.DeepEqual(got.CoveredThrough, &covered) {
				t.Fatal("incomplete or older run included in coverage", got)
			}
			if got.Totals.HoldsOffered != kept || got.Totals.ExpiredHolds != kept || got.Totals.Resumes != 0 || !reflect.DeepEqual(got.Totals.Refusals, []model.AssistReasonCount{{Reason: "newer refusal", Count: kept * perRun}, {Reason: "not armed: reads a secret", Count: kept}}) {
				t.Fatal("counts mix complete and incomplete runs", got)
			}
			q.Since = droppedStart.Add(time.Millisecond)
			want, err := s.AssistStats(t.Context(), q)
			requireOK(t, err)
			if want.Partial || !reflect.DeepEqual(got.Totals, want.Totals) || !reflect.DeepEqual(got.Repositories, want.Repositories) || !reflect.DeepEqual(got.RefusalsSince, want.RefusalsSince) {
				t.Fatal("partial result differs from the fully loaded cohort", got, want)
			}
		})
	}
}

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
	facts, partial, err := statsChildren(t.Context(), tx, facts)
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
