package store

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func filterIssueFixture(t *testing.T, count int) *Store {
	t.Helper()
	s := testStore(t)
	tx, err := s.writer.BeginTx(t.Context(), nil)
	requireOK(t, err)
	defer func() { _ = tx.Rollback() }()
	for i := 1; i <= count; i++ {
		state := model.IssueOpen
		if i%2 == 0 {
			state = model.IssueClosed
		}
		v := model.Issue{Priority: model.IssueMedium, ID: int64(i), Revision: 1, Kind: model.IssueManual, State: state, Title: fmt.Sprintf("Cache transport %d", i), Body: strings.Repeat("long invented description ", 340) + "NeedleText", Repo: "origin/team/widget", Upstream: "origin", Labels: []string{"ready"}, Milestones: []int64{int64(3000 + i%2)}, CreatedAt: s.options.Clock(), UpdatedAt: s.options.Clock()}
		_, err = tx.ExecContext(t.Context(), `INSERT INTO issues(id,revision,upstream,repo,state,value) VALUES(?,1,?,?,?,?)`, v.ID, v.Upstream, v.Repo, v.State, encode(v))
		requireOK(t, err)
	}
	for _, v := range []model.Issue{
		{ID: 3000, Revision: 1, Kind: model.IssueMilestone, Title: "Transport phase", State: model.IssueOpen, Upstream: "origin", Repo: "origin/team/widget"},
		{ID: 3001, Revision: 1, Kind: model.IssueMilestone, Title: "Transport part", State: model.IssueOpen, Upstream: "origin", Repo: "origin/team/widget", Milestones: []int64{3000}},
	} {
		_, err = tx.ExecContext(t.Context(), `INSERT INTO issues(id,revision,upstream,repo,state,value) VALUES(?,1,?,?,?,?)`, v.ID, v.Upstream, v.Repo, v.State, encode(v))
		requireOK(t, err)
	}
	seedFixtureMemberships(t, tx)
	requireOK(t, tx.Commit())
	return s
}

func TestIssueListFilterFieldsAndViewCounts(t *testing.T) {
	s := filterIssueFixture(t, 12)
	for _, q := range []string{"CACHE", "needletext", "TEAM/WIDGET", "ready", "#1"} {
		page, err := s.ScopedIssues(t.Context(), stateport.IssueScope{Global: true}, model.IssueFilter{Query: q, State: "open", View: "open", Limit: 2})
		requireOK(t, err)
		if len(page.Issues) == 0 || page.Counts.Open == 0 || page.Counts.Closed == 0 {
			t.Fatalf("query %q lost matches/counts: %+v", q, page)
		}
		for _, issue := range page.Issues {
			if issue.State != model.IssueOpen {
				t.Fatal("filter changed view", q, issue)
			}
		}
	}
	page, err := s.ScopedIssues(t.Context(), stateport.IssueScope{Global: true}, model.IssueFilter{Query: "#12", State: "closed", View: "closed", Limit: 2})
	requireOK(t, err)
	if len(page.Issues) != 1 || page.Issues[0].ID != 12 {
		t.Fatalf("number filter: %+v", page)
	}
	page, err = s.ScopedIssues(t.Context(), stateport.IssueScope{Upstreams: []string{"hidden"}}, model.IssueFilter{Query: "ready", State: "all", Limit: 50})
	requireOK(t, err)
	if len(page.Issues) != 0 {
		t.Fatal("query broadened scope")
	}
}

func TestRunListFilterFieldsCountsAndPaging(t *testing.T) {
	s, repos := sizedListCostFixture(t, 120)
	_, err := s.writer.ExecContext(t.Context(), `UPDATE runs SET summary=json_set(summary,'$.commit_sha','FEEDFACE') WHERE id LIKE 'list-cost-%'`)
	requireOK(t, err)
	for _, q := range []string{"LIST-COST", "feedface", "TEAM/COST", "TOPIC"} {
		f := stateport.RunFilter{Query: q, Repositories: repos, Limit: 3}
		rows, _, err := s.readRunPage(t.Context(), f)
		requireOK(t, err)
		if len(rows) != 3 {
			t.Fatalf("query %q rows=%d", q, len(rows))
		}
		requireRunTextMatches(t, rows, q)
		groups, err := s.RunCountGroups(t.Context(), f)
		requireOK(t, err)
		n := 0
		for _, g := range groups {
			n += g.Count
		}
		if n < 100 {
			t.Fatalf("query %q counts=%d", q, n)
		}
		f.Cursor = rows[2].ID
		next, err := s.Runs(t.Context(), f)
		requireOK(t, err)
		if len(next) != 3 || next[0].Sequence >= rows[2].Sequence {
			t.Fatal("filter changed paging order")
		}
		f.Latest = true
		latest, err := s.Runs(t.Context(), f)
		requireOK(t, err)
		if len(latest) == 0 {
			t.Fatal("query lost latest selection")
		}
	}
	rows, err := s.Runs(t.Context(), stateport.RunFilter{Query: "list-cost", Repositories: []string{"hidden/team/repo"}, Limit: 50})
	requireOK(t, err)
	if len(rows) != 0 {
		t.Fatal("query broadened scope")
	}
}

func requireRunTextMatches(t *testing.T, rows []stateport.Run, q string) {
	t.Helper()
	for _, row := range rows {
		commit := ""
		if row.CommitSHA != nil {
			commit = *row.CommitSHA
		}
		if !strings.Contains(strings.ToLower(row.ID+" "+commit+" "+row.Repo+" "+row.Ref), strings.ToLower(q)) {
			t.Fatalf("query %q returned %s", q, row.ID)
		}
	}
}

func TestIssueFilterScopedSnapshotMatchesSQL(t *testing.T) {
	s := filterIssueFixture(t, 12)
	for _, f := range []model.IssueFilter{
		{Query: "cache", Label: "ready"}, {Query: "cache", Milestone: 3000}, {Query: "cache", Milestone: 3001, Label: "ready"}, {Query: "cache", Unassigned: true}, {Query: "cache", Milestones: []int64{3000, 3001}}, {Query: "cache", Milestones: []int64{0, 3001}},
	} {
		f.Limit = 3
		f.State = "all"
		list := listTimeRead(t, s, f)
		query, _ := list.pageQuery()
		if strings.Contains(query, "json_extract") || strings.Contains(query, "oberth_contains_fold") {
			t.Fatal("filtered page rescans authored text", query)
		}
		page, err := s.ScopedIssues(t.Context(), stateport.IssueScope{Global: true}, f)
		requireOK(t, err)
		oracle := stateport.IssuePage{Issues: page.Issues}
		requireOK(t, list.totals(t.Context(), &oracle))
		if !reflect.DeepEqual(page.Counts, oracle.Counts) || page.Total != oracle.Total || page.Offset != oracle.Offset {
			t.Fatalf("scoped snapshot differs from SQL: %+v\n%+v\n%+v", f, page, oracle)
		}
	}
}

func TestListFilterUnicodeCase(t *testing.T) {
	issues := filterIssueFixture(t, 2)
	_, err := issues.writer.ExecContext(t.Context(), `UPDATE issues SET value=json_set(value,'$.title','Café transport','$.labels',json('["ready"]')),revision=revision+1`)
	requireOK(t, err)
	for _, label := range []string{"", "ready"} {
		page, err := issues.ScopedIssues(t.Context(), stateport.IssueScope{Global: true}, model.IssueFilter{Query: "CAFÉ", Label: label, State: "open", View: "open", Limit: 50})
		requireOK(t, err)
		if len(page.Issues) != 1 {
			t.Fatalf("Unicode issue filter label=%q: %+v", label, page)
		}
	}
	runs, repos := sizedListCostFixture(t, 2)
	_, err = runs.writer.ExecContext(t.Context(), `UPDATE runs SET ref='refs/heads/café'`)
	requireOK(t, err)
	rows, err := runs.Runs(t.Context(), stateport.RunFilter{Query: "CAFÉ", Repositories: repos, Limit: 50})
	requireOK(t, err)
	if len(rows) != 2 {
		t.Fatalf("Unicode run filter: %d rows", len(rows))
	}
}

// Diagnostic timings are evidence, not wall-clock assertions on a shared host.
func TestListFilterCopySizeMeasurement(t *testing.T) {
	s := filterIssueFixture(t, 2000)
	var bodyBytes int
	requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT length(CAST(json_extract(value,'$.body') AS BLOB)) FROM issues WHERE id=1`).Scan(&bodyBytes))
	_, err := s.ScopedIssues(t.Context(), stateport.IssueScope{Global: true}, model.IssueFilter{State: "open", View: "open", Limit: 50})
	requireOK(t, err)
	for _, q := range []string{"needletext", "widget", "no invented match"} {
		start := time.Now() //nolint:forbidigo // Measure actual query cost without a wall-clock assertion.
		for range 5 {
			_, err := s.ScopedIssues(t.Context(), stateport.IssueScope{Global: true}, model.IssueFilter{Query: q, State: "open", View: "open", Workspace: true, Limit: 50})
			requireOK(t, err)
		}
		t.Logf("issues=2000 body_bytes=%d query=%q list+counts+workspace mean=%s", bodyBytes, q, time.Since(start)/5) //nolint:forbidigo // Record measured query cost.
	}
	for _, f := range []model.IssueFilter{{Query: "needletext", Label: "ready"}, {Query: "needletext", Milestone: 3000}, {Query: "needletext", Milestone: 3001, Label: "ready"}, {Query: "needletext", Milestones: []int64{3000, 3001}, Label: "ready"}} {
		f.State = "open"
		f.View = model.IssueViewOpen
		f.Limit = 50
		f.Workspace = true
		start := time.Now() //nolint:forbidigo // Measure actual query cost without a wall-clock assertion.
		for range 5 {
			_, err := s.ScopedIssues(t.Context(), stateport.IssueScope{Global: true}, f)
			requireOK(t, err)
		}
		t.Logf("issues=2000 query=%q label=%q milestone=%d milestones=%v composed list+counts+workspace mean=%s", f.Query, f.Label, f.Milestone, f.Milestones, time.Since(start)/5) //nolint:forbidigo // Record measured query cost.
	}
	runs, repos := sizedListCostFixture(t, 5000)
	_, err = runs.writer.ExecContext(t.Context(), `UPDATE runs SET admission=(SELECT admission FROM runs ORDER BY sequence LIMIT 1)`)
	requireOK(t, err)
	var admissionBytes int
	requireOK(t, runs.readers.QueryRowContext(t.Context(), `SELECT length(admission) FROM runs LIMIT 1`).Scan(&admissionBytes))
	t.Logf("measurement run admission_bytes=%d", admissionBytes)

	for _, q := range []string{"topic", "cost-04", "no invented match"} {
		f := stateport.RunFilter{Query: q, Repositories: repos, Limit: 50}
		start := time.Now() //nolint:forbidigo // Measure actual query cost without a wall-clock assertion.
		for range 5 {
			_, _, err := runs.readRunPage(t.Context(), f)
			requireOK(t, err)
		}
		t.Logf("runs=5000 query=%q list mean=%s", q, time.Since(start)/5) //nolint:forbidigo // Record measured query cost.
		start = time.Now()                                                //nolint:forbidigo // Measure actual query cost without a wall-clock assertion.
		for range 5 {
			_, err := runs.RunCountGroups(t.Context(), f)
			requireOK(t, err)
		}
		t.Logf("runs=5000 query=%q grouped-counts mean=%s", q, time.Since(start)/5) //nolint:forbidigo // Record measured query cost.
	}
}

func TestRunListFilterDoesNotJoinFields(t *testing.T) {
	s, repos := sizedListCostFixture(t, 3)
	_, err := s.writer.ExecContext(t.Context(), `UPDATE runs SET summary=json_set(summary,'$.commit_sha','FEEDFACE') WHERE id LIKE 'list-cost-%'`)
	requireOK(t, err)
	f := stateport.RunFilter{Query: "FEEDFACE origin/", Repositories: repos, Limit: 50}
	rows, err := s.Runs(t.Context(), f)
	requireOK(t, err)
	groups, err := s.RunCountGroups(t.Context(), f)
	requireOK(t, err)
	if len(rows) != 0 || len(groups) != 0 {
		t.Fatalf("query joined fields: rows=%d counts=%+v", len(rows), groups)
	}
}
