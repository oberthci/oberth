package store

import (
	"database/sql"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

// planStatisticsFixture holds 49 repositories, a long finished run history
// with one completion every two minutes, a few active runs, timing receipts
// and observed issue leases.
func planStatisticsFixture(t *testing.T, runs int) (*Store, []string) {
	t.Helper()
	s := testStore(t)
	seed, _ := accepted(t, s, "plan-seed")
	repos := []string{}
	for i := range 49 {
		name := fmt.Sprintf("origin/team/plan-%02d", i)
		_, err := s.RegisterRepository(t.Context(), stateport.Action{Actor: "operator"}, name)
		requireOK(t, err)
		repos = append(repos, name)
	}
	now := s.options.Clock().UTC()
	tx, err := s.writer.BeginTx(t.Context(), nil)
	requireOK(t, err)
	_, err = tx.ExecContext(t.Context(), `WITH RECURSIVE n(i) AS(VALUES(1) UNION ALL SELECT i+1 FROM n WHERE i<?),
 timed AS(SELECT i,strftime('%Y-%m-%dT%H:%M:%SZ',?,printf('-%d minutes',(?-i)*2)) AS at,
 CASE WHEN i%1000=0 THEN 'running' WHEN i%1000=1 THEN 'queued' WHEN i%3=0 THEN 'failed' ELSE 'passed' END AS status FROM n)
 INSERT INTO runs(id,repo_id,ref,status,release,origin,summary,step_count,steps_planned_exact,steps_pending)
 SELECT 'plan-'||i,repositories.id,'refs/heads/main',timed.status,0,runs.origin,
 json_set(runs.summary,'$.id','plan-'||i,'$.repo',repositories.canonical,'$.status',timed.status,'$.created_at',timed.at,
  '$.finished_at',CASE WHEN timed.status IN ('queued','running') THEN NULL ELSE timed.at END),1,1,1
 FROM timed JOIN repositories ON repositories.canonical=printf('origin/team/plan-%02d',i%49) JOIN runs ON runs.id=?`,
		runs, now.Format(time.RFC3339), runs, seed.ID)
	requireOK(t, err)
	_, err = tx.ExecContext(t.Context(), `INSERT INTO native_timing SELECT id,'workflow','','{}' FROM runs WHERE sequence%10=0`)
	requireOK(t, err)
	_, err = tx.ExecContext(t.Context(), `WITH RECURSIVE n(i) AS(VALUES(1) UNION ALL SELECT i+1 FROM n WHERE i<5000)
 INSERT INTO issues(id,revision,upstream,repo,state,value) SELECT i,1,'origin',printf('origin/team/plan-%02d',i%49),CASE WHEN i%4=0 THEN 'closed' ELSE 'open' END,'{}' FROM n`)
	requireOK(t, err)
	_, err = tx.ExecContext(t.Context(), `INSERT INTO issue_leases(issue_id,value,released,observed) SELECT id,json_object('agent','agent-'||(id%50),'host','node'),id%3=0,id%2 FROM issues`)
	requireOK(t, err)
	requireOK(t, tx.Commit())
	return s, repos
}

// analyzeStore gathers statistics and compiles later plans on fresh
// connections, as a restarted server would.
func analyzeStore(t *testing.T, s *Store) {
	t.Helper()
	_, err := s.writer.ExecContext(t.Context(), "ANALYZE")
	requireOK(t, err)
	requireOK(t, s.readers.Close())
	s.readers = pool(s.path, "ro", s.options, 8)
}

func claimMembers(repos ...string) []model.Issue {
	members := []model.Issue{}
	for _, repo := range repos {
		members = append(members, model.Issue{Repo: repo, Lock: &model.IssueLock{}})
	}
	return members
}

type planQuery struct {
	name   string
	query  string
	args   []any
	stable bool     // the join order must not move with statistics
	want   []string // plan lines that must appear, in this order
	scans  []string // whole-table reads the query needs, as plan lines
}

// storeQueryPlans returns the queries named in #2587 and #2611 for two of
// the repositories.
func storeQueryPlans(repos []string) []planQuery {
	chosen := repos[:2]
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	counts, countArgs := runCountsQuery(chosen)
	scope := repositoryIssueScope(chosen)
	queries := []planQuery{
		{"statsClaimRunEnds", statsClaimRunEndsQuery, statsClaimWindow(claimMembers(chosen...), start), true, []string{
			"SEARCH runs USING COVERING INDEX run_hold_candidates (<expr>=?)",
			"SEARCH runs USING COVERING INDEX run_hold_candidates (<expr>>?)",
			"SEARCH r USING INTEGER PRIMARY KEY (rowid=?)",
			"SEARCH p USING INTEGER PRIMARY KEY (rowid=?)"}, nil},
		{"readLeaseRuns", leaseRunsQuery, []any{encode(chosen)}, true, []string{
			"SEARCH r USING INDEX run_status (status=?)",
			"SEARCH p USING INTEGER PRIMARY KEY (rowid=?)",
			"SEARCH n USING INDEX sqlite_autoindex_native_steps_1 (run_id=?) LEFT-JOIN"}, nil},
		{"RunCounts", counts, countArgs, true, []string{
			"SEARCH repositories USING COVERING INDEX sqlite_autoindex_repositories_1 (canonical=?)",
			"SEARCH runs USING COVERING INDEX run_repo_status (repo_id=?)"}, nil},
		{"leaseMembersFrom", `SELECT issues.id,repo,upstream,state,l.value FROM ` + leaseMembersFrom + `(` + scope.sql + `)`, scope.args, true, []string{
			"SCAN l USING INDEX issue_lease_observation",
			"SEARCH issues USING INTEGER PRIMARY KEY (rowid=?)"}, nil},
		{"relatedLeaseQuery", `SELECT issues.id,repo,upstream,state,l.value FROM ` + relatedLeaseQuery, []any{`[{"agent":"agent-1","host":"node","owner":""}]`}, true, []string{
			"SEARCH l USING INDEX issue_lease_session (agent=? AND host=?)",
			"SEARCH issues USING INTEGER PRIMARY KEY (rowid=?)"}, nil},
		{"nextNativeTimingRunSQL", nextNativeTimingRunSQL, []any{sql.Named("after", "plan-5"), sql.Named("before", "2026-01-01")}, true, []string{
			"SEARCH t USING PRIMARY KEY (run_id>?)",
			"SEARCH r USING INDEX sqlite_autoindex_runs_1 (id=?)"}, nil},
		// The issue list reads every claim of its scope's open issues. The claim
		// table holds at most one row per issue, so it leads.
		{"leaseHistoryFrom", `SELECT issues.id,repo,upstream,state,l.value FROM ` + leaseHistoryFrom + `(` + scope.sql + `)`, scope.args, true, []string{
			"SCAN l",
			"SEARCH issues USING INTEGER PRIMARY KEY (rowid=?)"}, []string{"SCAN l"}},
		{"branchClaimsQuery", branchClaimsQuery, []any{chosen[0], "refs/heads/main"}, true, []string{
			"SCAN l",
			"SEARCH i USING INTEGER PRIMARY KEY (rowid=?)"}, []string{"SCAN l"}},
		// The open-time reconcile reads every open issue once; no index reads
		// issues by repository.
		{"releasedIssueReposQuery", releasedIssueReposQuery, nil, true, []string{
			"SCAN i",
			"SEARCH r USING COVERING INDEX sqlite_autoindex_repositories_1 (canonical=?)"}, []string{"SCAN i"}},
		// The recent runs are a co-routine; the scans below read co-routines.
		{"typicalCPUQuery", typicalCPUQuery, []any{int64(1), cpuHistoryWindow, encode([]string{"build"}), cpuHistorySamples}, true, []string{
			"SEARCH runs USING INDEX run_history (repo_id=?)",
			"SCAN r",
			"SEARCH n USING INDEX sqlite_autoindex_native_steps_1 (run_id=?)",
			"SEARCH t USING PRIMARY KEY (run_id=? AND kind=? AND path=?)"},
			[]string{"SCAN r", "SCAN (subquery-7)", "SCAN measured", "SCAN (subquery-6)", "SCAN recent"}},
	}
	// runReadSource serves both run lists and their status groups. The
	// window, active and hold forms keep one join order; the other filters
	// keep the planner's choice between the repository and the filter's index.
	forms := []struct {
		name   string
		change func(*stateport.RunFilter)
		stable bool
		want   []string
	}{
		{"window", func(f *stateport.RunFilter) { f.Since = start }, true, []string{
			"SEARCH repositories USING COVERING INDEX sqlite_autoindex_repositories_1 (canonical=?)",
			"SEARCH runs USING INDEX run_history (repo_id=?)"}},
		{"active", func(f *stateport.RunFilter) { f.Active = true }, true, []string{
			"SEARCH runs USING INDEX run_status (status=?)",
			"SEARCH repositories USING INTEGER PRIMARY KEY (rowid=?)"}},
		{"hold", func(f *stateport.RunFilter) { f.HoldFinishedSince = &start }, true, []string{
			"SEARCH runs USING COVERING INDEX run_hold_candidates (<expr>=?)",
			"SEARCH runs USING INTEGER PRIMARY KEY (rowid=?)"}},
		{"repositories", func(*stateport.RunFilter) {}, false, nil},
		{"ref", func(f *stateport.RunFilter) { f.Ref = "refs/heads/main" }, false, nil},
		{"status", func(f *stateport.RunFilter) { f.Status = "failed" }, false, nil},
		{"commit", func(f *stateport.RunFilter) { f.CommitSHA = "aaaa" }, false, nil},
		{"actor", func(f *stateport.RunFilter) { f.Actor = "operator" }, false, nil},
		{"trigger", func(f *stateport.RunFilter) { f.Trigger = "branch" }, false, nil},
	}
	for _, form := range forms {
		f := stateport.RunFilter{Repositories: chosen, Limit: 50}
		form.change(&f)
		groups, groupArgs := runCountGroupsQuery(f)
		list, listArgs := runListSelection(f, 0)
		queries = append(queries,
			planQuery{"runReadSource/groups/" + form.name, groups, groupArgs, form.stable, form.want, nil},
			planQuery{"runReadSource/list/" + form.name, list, listArgs, form.stable, form.want, nil})
	}
	return queries
}

func planLines(plan string) []string {
	lines := []string{}
	for line := range strings.SplitSeq(strings.TrimSpace(plan), "\n") {
		lines = append(lines, strings.TrimSpace(line))
	}
	return lines
}

// fullScans returns the plan lines that walk a table or an index without a
// key, except the ones a query needs. JSON arguments are virtual tables. The
// lease observation index holds only observed claims.
func fullScans(plan string, needed []string) []string {
	scans := []string{}
	for _, line := range planLines(plan) {
		if !strings.HasPrefix(line, "SCAN ") || strings.Contains(line, "json_each") || strings.Contains(line, " VIRTUAL TABLE ") || slices.Contains(needed, line) ||
			line == "SCAN l USING INDEX issue_lease_observation" || line == "SCAN candidates" || line == "SCAN hold_candidates" {
			continue
		}
		scans = append(scans, line)
	}
	return scans
}

// planAccess keeps the table and index accesses of a plan in their order.
// A Bloom filter only skips lookups that would miss; it does not move them.
func planAccess(plan string) []string {
	return slices.DeleteFunc(planLines(plan), func(line string) bool {
		return !strings.HasPrefix(line, "SEARCH ") && !strings.HasPrefix(line, "SCAN ")
	})
}

// joinOrder keeps the tables of a plan in the order they are read.
func joinOrder(plan string) []string {
	order := []string{}
	for _, line := range planAccess(plan) {
		order = append(order, strings.Fields(line)[1])
	}
	return order
}

func requirePlanLines(t *testing.T, name, plan string, want []string) {
	t.Helper()
	lines := planLines(plan)
	at := 0
	for _, line := range want {
		i := slices.Index(lines[at:], line)
		if i < 0 {
			t.Fatalf("%s plan lacks %q after line %d:\n%s", name, line, at, plan)
		}
		at += i + 1
	}
}

func TestStoreQueryPlansWithAndWithoutStatistics(t *testing.T) {
	s, repos := planStatisticsFixture(t, 20000)
	before := map[string]string{}
	for _, q := range storeQueryPlans(repos) {
		before[q.name] = boundQueryPlan(t, s, q.query, q.args)
	}
	analyzeStore(t, s)
	for _, q := range storeQueryPlans(repos) {
		after := boundQueryPlan(t, s, q.query, q.args)
		t.Logf("%s without statistics:\n%swith statistics:\n%s", q.name, before[q.name], after)
		for _, plan := range []string{before[q.name], after} {
			if scans := fullScans(plan, q.scans); len(scans) > 0 {
				t.Fatalf("%s scans %q:\n%s", q.name, scans, plan)
			}
			requirePlanLines(t, q.name, plan, q.want)
		}
		if q.stable && !slices.Equal(planAccess(after), planAccess(before[q.name])) {
			t.Fatalf("%s plan moved with statistics:\n%s\nto\n%s", q.name, before[q.name], after)
		}
	}
	// Statistics from another store can favour the other join order. The
	// first set has few runs and issues and many repositories, leases and
	// timing receipts. The other two have many runs and issues and few of
	// the rest, with one row and with many rows per run or issue key. The
	// index choice may follow such numbers; the stable joins keep their order.
	for i, skew := range []string{`UPDATE sqlite_stat1 SET stat=CASE
 WHEN tbl IN ('runs','issues','native_steps') THEN CASE WHEN idx IS NULL THEN '10' ELSE '10 1 1 1 1' END
 ELSE CASE WHEN idx IS NULL THEN '1000000' ELSE '1000000 100000 100000 100000' END END`, `UPDATE sqlite_stat1 SET stat=CASE
 WHEN tbl IN ('runs','issues') THEN CASE WHEN idx IS NULL THEN '1000000' ELSE '1000000 1 1 1' END
 ELSE CASE WHEN idx IS NULL THEN '10' ELSE '10 100 100 100' END END`, `UPDATE sqlite_stat1 SET stat=CASE
 WHEN tbl IN ('runs','issues') THEN CASE WHEN idx IS NULL THEN '1000000' ELSE '1000000 100 100 100' END
 ELSE CASE WHEN idx IS NULL THEN '10' ELSE '10 100 100 100' END END`} {
		_, err := s.writer.ExecContext(t.Context(), skew)
		requireOK(t, err)
		requireOK(t, s.readers.Close())
		s.readers = pool(s.path, "ro", s.options, 8)
		for _, q := range storeQueryPlans(repos) {
			if !q.stable {
				continue
			}
			skewed := boundQueryPlan(t, s, q.query, q.args)
			t.Logf("%s with skewed statistics %d:\n%s", q.name, i+1, skewed)
			if !slices.Equal(joinOrder(skewed), joinOrder(before[q.name])) {
				t.Fatalf("%s plan moved with skewed statistics %d:\n%s\nto\n%s", q.name, i+1, before[q.name], skewed)
			}
		}
	}
}

// statsClaimReference is the claim read before the window bound: every
// finished run of the chosen repositories, filtered by completion time.
const statsClaimReference = `SELECT r.id FROM runs r JOIN repositories p ON p.id=r.repo_id WHERE r.status IN ('passed','failed','cancelled') AND p.canonical IN (SELECT value FROM json_each(?)) AND (json_extract(r.summary,'$.finished_at') IS NULL OR julianday(json_extract(r.summary,'$.finished_at'))>=julianday(?))`

func TestStatsClaimRunEndsReadsOnlyTheClaimWindow(t *testing.T) {
	const runs = 100000
	s, repos := planStatisticsFixture(t, runs)
	now := s.options.Clock().UTC()
	start := now.Add(-24 * time.Hour)
	// A third of the repositories: a read that follows their history costs
	// several times the bound with and without statistics.
	chosen := repos[:16]
	members := claimMembers(chosen...)
	// Completions half a second before the window and exactly at its start
	// sit next to the index bound; only the second belongs to the window.
	_, err := s.writer.ExecContext(t.Context(), `UPDATE runs SET summary=json_set(summary,'$.finished_at',CASE id WHEN 'plan-49' THEN ? ELSE ? END) WHERE id IN ('plan-49','plan-50')`,
		start.Add(-500*time.Millisecond).Format(time.RFC3339Nano), start.Format(time.RFC3339Nano))
	requireOK(t, err)
	want := claimRunIDs(t, s, statsClaimReference, encode(chosen), start.Format(time.RFC3339Nano))
	if !slices.Contains(want, "plan-50") || slices.Contains(want, "plan-49") || len(want) < 200 || len(want) > 260 {
		t.Fatal("fixture window", len(want), want)
	}
	const bound = 80000
	for _, analyzed := range []bool{false, true} {
		if analyzed {
			analyzeStore(t, s)
		}
		args := statsClaimWindow(members, start)
		if got := claimRunIDs(t, s, statsClaimRunEndsQuery, args...); !slices.Equal(got, want) {
			t.Fatalf("analyzed=%t claim window read %v, want %v", analyzed, got, want)
		}
		// The window holds 720 completions across all 49 repositories; the
		// read must not grow with the 100k-run history.
		returned, examined, steps := holdSQLWork(t, s, statsClaimRunEndsQuery, args)
		_, _, history := holdSQLWork(t, s, statsClaimReference, []any{encode(chosen), start.Format(time.RFC3339Nano)})
		t.Logf("analyzed=%t returned=%d full-scan steps=%d VM steps=%d bound=%d history read=%d", analyzed, returned, examined, steps, bound, history)
		if returned != len(want) || examined != 0 || steps > bound {
			t.Fatalf("analyzed=%t claim read returned=%d full-scan steps=%d VM steps=%d", analyzed, returned, examined, steps)
		}
		if history < 3*bound {
			t.Fatalf("analyzed=%t the history read costs %d VM steps, under 3x the %d bound", analyzed, history, bound)
		}
		requireClaimReadTime(t, func() {
			tx, err := s.readers.BeginTx(t.Context(), &sql.TxOptions{ReadOnly: true})
			requireOK(t, err)
			_, err = statsClaimRunEnds(t.Context(), tx, members, now)
			requireOK(t, err)
			requireOK(t, tx.Rollback())
		})
	}
}

// requireClaimReadTime logs the claim read's time. Wall-clock time depends on
// the host, so the 10 ms bound is opt-in, as for TestFirstListsAfterOpenTiming;
// the step bound is the gate.
func requireClaimReadTime(t *testing.T, read func()) {
	t.Helper()
	began := time.Now() //nolint:forbidigo // Diagnostic timing; asserted only when opted in.
	read()
	elapsed := time.Since(began) //nolint:forbidigo // Diagnostic timing; asserted only when opted in.
	t.Logf("claim read took %s", elapsed)
	if os.Getenv("STATSCLAIM_TIMING") != "" && elapsed >= 10*time.Millisecond {
		t.Fatalf("claim read took %s at 100k runs", elapsed)
	}
}

// claimRunIDs returns the sorted run ids of a claim read; the id is its
// first column.
func claimRunIDs(t *testing.T, s *Store, query string, args ...any) []string {
	t.Helper()
	rows, err := s.readers.QueryContext(t.Context(), query, args...)
	requireOK(t, err)
	columns, err := rows.Columns()
	requireOK(t, err)
	ids := []string{}
	requireOK(t, deliveryRows(rows, nil, func(rows *sql.Rows) error {
		values := make([]any, len(columns))
		var id string
		values[0] = &id
		for i := 1; i < len(values); i++ {
			values[i] = new(any)
		}
		err := rows.Scan(values...)
		ids = append(ids, id)
		return err
	}))
	slices.Sort(ids)
	return ids
}
