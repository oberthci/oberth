package store

import (
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/stateport"
)

func fiftyThousandHoldRuns(t *testing.T) (*Store, stateport.Run) {
	t.Helper()
	s := testStore(t)
	r, _ := accepted(t, s, "seed")
	at := r.CreatedAt.UTC().Format(time.RFC3339Nano)
	old := r.CreatedAt.Add(-48 * time.Hour).UTC().Format(time.RFC3339Nano)
	_, err := s.writer.ExecContext(t.Context(), `UPDATE runs SET status='passed',summary=json_set(summary,'$.status','passed','$.finished_at',?)`, old)
	requireOK(t, err)
	_, err = s.writer.ExecContext(t.Context(), `WITH RECURSIVE n(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM n WHERE i<49999)
 INSERT INTO runs(id,repo_id,ref,status,release,origin,summary,step_count,steps_planned_exact,steps_pending)
 SELECT printf('run-%05d',i),?,'refs/heads/main',CASE WHEN i<=20 THEN 'running' ELSE 'passed' END,0,json_object('assist_requested',json('true'),'workflow_uid',printf('native-%05d',i)),
 json_object('id',printf('run-%05d',i),'repo',?,'ref','refs/heads/main','status',CASE WHEN i<=20 THEN 'running' ELSE 'passed' END,'created_at',?,'finished_at',CASE WHEN i<=20 THEN NULL ELSE ? END),0,1,0 FROM n`, r.RepositoryID, r.Repo, old, old)
	requireOK(t, err)
	_, err = s.writer.ExecContext(t.Context(), `INSERT INTO assist_cycles(run_id,seq,step,actor,native_uid,node_id,pod_uid,hold_generation,started_at,finished_at,outcome)
 SELECT id,1,'build','operator',json_extract(origin,'$.workflow_uid'),'build','pod',1,?,CASE WHEN sequence<=21 THEN NULL ELSE ? END,CASE WHEN sequence<=21 THEN 'open' ELSE 'abandoned' END FROM runs WHERE id<>'seed'`, at, at)
	requireOK(t, err)
	return s, r
}
