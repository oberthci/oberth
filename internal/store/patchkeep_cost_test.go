package store

import (
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/stateport"
)

func TestPatchKeepOwnerCandidatesAtSixtyThousandRuns(t *testing.T) {
	s := testStore(t)
	r, _ := accepted(t, s, "owner-seed")
	old := r.CreatedAt.Add(-48 * time.Hour).UTC().Format(time.RFC3339Nano)
	_, err := s.writer.ExecContext(t.Context(), `UPDATE runs SET status='passed',summary=json_set(summary,'$.status','passed','$.finished_at',?)`, old)
	requireOK(t, err)
	_, err = s.writer.ExecContext(t.Context(), `WITH RECURSIVE n(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM n WHERE i<59999)
 INSERT INTO runs(id,repo_id,ref,status,release,origin,summary,step_count,steps_planned_exact,steps_pending)
 SELECT printf('owner-%05d',i),?,'refs/heads/topic',CASE WHEN i<=10 THEN 'running' ELSE 'passed' END,0,'{}',
 json_object('id',printf('owner-%05d',i),'repo',?,'ref','refs/heads/topic','status',CASE WHEN i<=10 THEN 'running' ELSE 'passed' END,'created_at',?,'finished_at',CASE WHEN i<=10 THEN NULL WHEN i<=20 THEN ? ELSE ? END),0,1,0 FROM n`, r.RepositoryID, r.Repo, old, r.CreatedAt.UTC().Format(time.RFC3339Nano), old)
	requireOK(t, err)
	cutoff := r.CreatedAt.Add(-24 * time.Hour)
	f := stateport.RunFilter{HoldFinishedSince: &cutoff, Limit: 128}
	for _, before := range []int64{0, 15} {
		q, args := runListQuery(f, before)
		rows, fullscan, steps := holdSQLWork(t, s, q, args)
		t.Logf("returned=%d fullscan=%d VM steps=%d", rows, fullscan, steps)
		if fullscan > 100 || steps > 10000 {
			t.Fatal("owner query scanned old history", fullscan, steps)
		}
		if before == 0 && rows != 20 || before == 15 && rows != 13 {
			t.Fatal(rows, before)
		}
		plan, err := s.readers.QueryContext(t.Context(), "EXPLAIN QUERY PLAN "+q, args...)
		requireOK(t, err)
		var details []string
		for plan.Next() {
			var id, parent, unused int
			var detail string
			requireOK(t, plan.Scan(&id, &parent, &unused, &detail))
			details = append(details, detail)
		}
		requireOK(t, plan.Err())
		requireOK(t, plan.Close())
		joined := strings.Join(details, "\n")
		if strings.Count(joined, "INDEX run_hold_candidates (") != 2 {
			t.Fatal("owner query lost its two index seeks", joined)
		}
		t.Log(joined)
	}
}
