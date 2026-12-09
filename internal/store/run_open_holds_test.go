package store

import (
	"github.com/oberthci/oberth/internal/stateport"
	"strings"
	"testing"
	"time"
)

func TestOpenHoldIndexAtFiftyThousandRuns(t *testing.T) {
	s := testStore(t)
	r, _ := accepted(t, s, "seed")
	at := r.CreatedAt.UTC().Format(time.RFC3339Nano)
	_, err := s.writer.ExecContext(t.Context(), `WITH RECURSIVE n(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM n WHERE i<49999)
 INSERT INTO runs(id,repo_id,ref,status,release,origin,summary,step_count,steps_planned_exact,steps_pending)
 SELECT printf('run-%05d',i),?,'refs/heads/main','running',0,json_object('assist_requested',json('true'),'workflow_uid',printf('native-%05d',i)),
 json_object('id',printf('run-%05d',i),'repo',?,'ref','refs/heads/main','status','running','created_at',?),0,1,0 FROM n`, r.RepositoryID, r.Repo, at)
	requireOK(t, err)
	_, err = s.writer.ExecContext(t.Context(), `INSERT INTO assist_cycles(run_id,seq,step,actor,native_uid,node_id,pod_uid,hold_generation,started_at,finished_at,outcome)
 SELECT id,1,'build','operator',json_extract(origin,'$.workflow_uid'),'build','pod',1,?,CASE WHEN sequence<=21 THEN NULL ELSE ? END,CASE WHEN sequence<=21 THEN 'open' ELSE 'abandoned' END FROM runs WHERE id<>'seed'`, at, at)
	requireOK(t, err)
	f := stateport.RunFilter{OpenHolds: new(true), Repositories: []string{r.Repo}, Limit: 7}
	assertOpenGroups(t, s, f, 20)
	for _, query := range []func(stateport.RunFilter) (string, []any){runCountGroupsQuery, func(f stateport.RunFilter) (string, []any) { return runListQuery(f, 0) }} {
		q, args := query(f)
		plan := openHoldQueryPlan(t, s, q, args...)
		t.Log(plan)
		if !strings.Contains(plan, "SCAN assist_cycles USING COVERING INDEX assist_open_node") || strings.Contains(plan, "run_history") || strings.Contains(plan, "SCAN runs") || strings.Contains(plan, "audit") {
			t.Fatal("held read must start at the current open-cycle index", plan)
		}
	}
	assertOpenHoldPages(t, s, f)
	// The seed and 49,979 released runs stay in Running; historical cycles subtract nothing.
	f.Cursor = ""
	f.Active = true
	f.OpenHolds = new(false)
	assertOpenGroups(t, s, f, 49980)
	q, args := runCountGroupsQuery(f)
	plan := openHoldQueryPlan(t, s, q, args...)
	t.Log(plan)
	if !strings.Contains(plan, "assist_open_node") || strings.Contains(plan, "audit") {
		t.Fatal("Running must exclude the same small open set", plan)
	}
	f.Active = false
	f.OpenHolds = new(true)
	f.Latest = true
	rows, err := s.Runs(t.Context(), f)
	requireOK(t, err)
	if len(rows) != 1 || rows[0].ID != "run-00020" {
		t.Fatal("latest must be selected inside open membership", rows)
	}
	// Two open nodes on one run are one Held run.
	_, err = s.writer.ExecContext(t.Context(), `INSERT INTO assist_cycles(run_id,seq,step,actor,native_uid,node_id,pod_uid,hold_generation,started_at,outcome) VALUES('run-00001',2,'test','operator','native-00001','test','other-pod',1,?,'open')`, at)
	requireOK(t, err)
	assertOpenGroups(t, s, f, 20)
	f.Repositories = []string{}
	assertOpenGroups(t, s, f, 0)
	t.Log("runs=50000 open-run membership=20 released=49979 never-held=1 Running=49980; duplicate open nodes count once")
}

func assertOpenGroups(t *testing.T, s *Store, f stateport.RunFilter, want int) {
	t.Helper()
	groups, err := s.RunCountGroups(t.Context(), f)
	requireOK(t, err)
	n := 0
	for _, g := range groups {
		n += g.Count
	}
	if n != want {
		t.Fatal("wrong current-cycle total", groups, want)
	}
}
func openHoldQueryPlan(t *testing.T, s *Store, q string, args ...any) string {
	t.Helper()
	rows, err := s.readers.QueryContext(t.Context(), "EXPLAIN QUERY PLAN "+q, args...)
	requireOK(t, err)
	defer rows.Close()
	var plan []string
	for rows.Next() {
		var id, parent, unused int
		var detail string
		requireOK(t, rows.Scan(&id, &parent, &unused, &detail))
		plan = append(plan, detail)
	}
	requireOK(t, rows.Err())
	return strings.Join(plan, "\n")
}

func assertOpenHoldPages(t *testing.T, s *Store, f stateport.RunFilter) {
	t.Helper()
	total := 0
	for {
		rows, err := s.Runs(t.Context(), f)
		requireOK(t, err)
		total += len(rows)
		if len(rows) < f.Limit {
			break
		}
		f.Cursor = rows[len(rows)-1].ID
	}
	if total != 20 {
		t.Fatal("held cursor lost or repeated runs", total)
	}

	f.Cursor = ""
	f.OpenHolds = new(false)
	rows, err := s.Runs(t.Context(), f)
	requireOK(t, err)
	if len(rows) == 0 || rows[0].ID != "run-49999" {
		t.Fatal("cache confused held and released membership", rows)
	}
	f.OpenHolds = new(true)
	rows, err = s.Runs(t.Context(), f)
	requireOK(t, err)
	if len(rows) == 0 || rows[0].ID != "run-00020" {
		t.Fatal("cache lost open membership", rows)
	}
}
