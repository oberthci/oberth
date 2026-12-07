package store

import (
	"reflect"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestAssistStatsAuditBudgetAcrossRuns(t *testing.T) {
	s, r := statsFixture(t)
	at := testOptions().Clock().Add(-time.Minute)
	cloneStatsRuns(t, s, r.ID, statsCloneBatch{50, at})
	_, err := s.writer.ExecContext(t.Context(), `WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i<30)
 INSERT INTO audit(actor,action,resource_type,resource_id,details,created_at,previous,hash)
 SELECT 'operator','run.assist','run',id,'{"RefusalReason":"newer refusal"}',?,'','' FROM runs,n WHERE id LIKE 'clone-50-%'`, at.Format(timestampFormat))
	requireOK(t, err)
	got, err := frozenAssistStats(t, s, stateport.AssistStatsFilter{Since: r.CreatedAt.Add(-time.Hour), Until: testOptions().Clock()})
	requireOK(t, err)
	if got.Partial || got.Totals.HoldsOffered != 5 || !reflect.DeepEqual(got.Totals.Refusals, []model.AssistReasonCount{{Reason: "hold generation changed", Count: 1}, {Reason: "newer refusal", Count: 1500}, {Reason: "not armed: reads a secret", Count: 51}}) {
		t.Fatal("audits in complete runs consumed another run's budget", got)
	}
}

func TestAssistStatsPageIncludesOnlyAssistedRuns(t *testing.T) {
	s, r := statsFixture(t)
	now := testOptions().Clock()
	cloneStatsRuns(t, s, r.ID, statsCloneBatch{999, now.Add(-time.Minute)})
	cloneStatsRuns(t, s, r.ID, statsCloneBatch{1001, now})
	_, err := s.writer.ExecContext(t.Context(), `UPDATE runs SET origin='{}' WHERE id LIKE 'clone-1001-%'`)
	requireOK(t, err)
	q := stateport.AssistStatsFilter{Since: r.CreatedAt.Add(-time.Hour), Until: now.Add(time.Hour)}
	got, err := frozenAssistStats(t, s, q)
	requireOK(t, err)
	if got.Partial || got.Totals.HoldsOffered != 5 || got.CoveredThrough == nil || !got.CoveredThrough.Equal(*r.StartedAt) {
		t.Fatal("assisted SQL filter or full-window coverage lost", got)
	}
	cloneStatsRuns(t, s, r.ID, statsCloneBatch{1, now.Add(-time.Minute)})
	got, err = frozenAssistStats(t, s, q)
	requireOK(t, err)
	if got.Partial || got.Totals.HoldsOffered != 5 || got.CoveredSequence != r.Sequence || got.RefusalsSince == nil {
		t.Fatal("page boundary lost oldest run", got)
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
	read := statsRead{tx: tx}
	page, capped, err := read.runs(t.Context(), stateport.AssistStatsFilter{Since: r.CreatedAt.Add(-time.Hour), Until: testOptions().Clock()}, statsCursor{})
	requireOK(t, err)
	facts, err := read.children(t.Context(), page.facts)
	requireOK(t, err)
	nodes := 0
	for _, f := range facts {
		nodes += len(f.Nodes)
	}
	if capped || nodes != 32 {
		t.Fatal("unrelated nodes consumed bounded cohort", capped, nodes)
	}
}

func TestAssistStatsFailedArmedStepBeforePickupIsUnknown(t *testing.T) {
	s, r := assistFixture(t)
	_, err := s.writer.ExecContext(t.Context(), `UPDATE runs SET admission=json_set(admission,'$.plan.entries',json('[{"plan_path":"build","hold_armed":true}]')) WHERE id=?`, r.ID)
	requireOK(t, err)
	_, err = s.writer.ExecContext(t.Context(), `INSERT INTO native_steps VALUES(?,?)`, r.ID, `[{"plan_path":"build","status":"failed"}]`)
	requireOK(t, err)
	got, err := frozenAssistStats(t, s, stateport.AssistStatsFilter{Since: r.CreatedAt.Add(-time.Hour), Until: r.CreatedAt.Add(time.Hour)})
	requireOK(t, err)
	if got.Totals.AssistedFailedRuns != 1 || got.Totals.FailedStepsWithoutRecordedHold != 1 || got.Totals.HoldsNotOffered != 0 || got.Totals.ExpiredHolds != 0 {
		t.Fatal("durable pre-pickup failure misclassified", got)
	}
}

func TestAssistStatsWholeWindowAcrossPages(t *testing.T) {
	s, r := statsFixture(t)
	now := testOptions().Clock()
	cloneStatsRuns(t, s, r.ID, statsCloneBatch{2101, now.Add(-time.Minute)})
	_, err := s.writer.ExecContext(t.Context(), `INSERT INTO assist_cycles(run_id,seq,step,actor,native_uid,node_id,pod_uid,hold_generation,started_at,finished_at,outcome)
 SELECT id,1,'build','operator',json_extract(origin,'$.workflow_uid'),'build','pod-build',1,?,?,'expired' FROM runs WHERE id LIKE 'clone-2101-%'`, now.Add(-time.Minute).Format(timestampFormat), now.Format(timestampFormat))
	requireOK(t, err)

	got, err := frozenAssistStats(t, s, stateport.AssistStatsFilter{Since: r.CreatedAt.Add(-time.Hour), Until: now})
	requireOK(t, err)
	if got.Partial || got.Totals.HoldsOffered != 2106 || got.Totals.ExpiredHolds != 2102 || len(got.Repositories) != 1 || got.Repositories[0].HoldsOffered != 2106 {
		t.Fatal("whole window lost runs or children across pages", got)
	}
	assertStatsFixtureDurations(t, got.Totals)
}

func TestAssistStatsPartialPrefixAcrossPagesWithTiedStarts(t *testing.T) {
	s, r := statsFixture(t)
	at := testOptions().Clock().Add(-time.Minute)
	cloneStatsRuns(t, s, r.ID, statsCloneBatch{130, at})
	_, err := s.writer.ExecContext(t.Context(), `INSERT INTO assist_cycles(run_id,seq,step,actor,native_uid,node_id,pod_uid,hold_generation,started_at,finished_at,outcome)
 SELECT id,1,'build','operator',json_extract(origin,'$.workflow_uid'),'build','pod-build',1,?,?,'expired' FROM runs WHERE id LIKE 'clone-130-%'`, at.Format(timestampFormat), at.Format(timestampFormat))
	requireOK(t, err)
	_, err = s.writer.ExecContext(t.Context(), `WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i<1001)
 INSERT INTO audit(actor,action,resource_type,resource_id,details,created_at,previous,hash)
 SELECT 'operator','run.assist','run','clone-130-2','{}',?,'','' FROM n`, at.Format(timestampFormat))
	requireOK(t, err)
	var sequence int64
	requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT sequence FROM runs WHERE id='clone-130-3'`).Scan(&sequence))
	got, err := frozenAssistStats(t, s, stateport.AssistStatsFilter{Since: r.CreatedAt.Add(-time.Hour), Until: testOptions().Clock()})
	requireOK(t, err)
	if !got.Partial || got.PartialReason != "run evidence rows: budget reached" || got.CoveredSequence != sequence || got.CoveredThrough == nil || !got.CoveredThrough.Equal(at) || got.Totals.HoldsOffered != 128 || got.Totals.ExpiredHolds != 128 || got.Totals.Resumes != 0 || got.RefusalsSince != nil {
		t.Fatal("partial result includes incomplete/older runs or loses tie boundary", got)
	}
}

// Cohort correctness must not depend on host speed; deadline behavior has its
// own fake-time test. Keep the production API and its timer in these reads.
func frozenAssistStats(t *testing.T, s *Store, f stateport.AssistStatsFilter) (model.AssistStats, error) {
	t.Helper()
	var out model.AssistStats
	var err error
	synctest.Test(t, func(t *testing.T) { out, err = s.AssistStats(t.Context(), f) })
	return out, err
}
