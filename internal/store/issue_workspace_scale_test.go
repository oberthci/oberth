package store

import (
	"encoding/json"
	"fmt"
	"github.com/oberthci/oberth/internal/actor"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

// The review fixture includes unrelated audit history and publications as well
// as actual delivery for every issue. Both list modes include counts and cursors.
func BenchmarkIssueWorkspaceReviewScale(b *testing.B) {
	s := reviewScaleStore(b, 1)
	for _, web := range []bool{false, true} {
		name := "issue_list"
		if web {
			name = "web_list"
		}
		for _, mode := range []string{"warm", "after_audit", "after_promotion/cold", "after_promotion/warm"} {
			b.Run(name+"/"+mode, func(b *testing.B) {
				benchmarkReviewReads(b, s, model.IssueFilter{State: "open", Limit: 20, Workspace: web}, mode)
			})
		}
	}
}
func benchmarkReviewReads(b *testing.B, s *Store, f model.IssueFilter, mode string) {
	readReviewPage(b, s, f)
	for b.Loop() {
		b.StopTimer()
		reviewWrite(b, s, mode)
		if mode == "after_promotion/warm" {
			readReviewPage(b, s, f)
		}
		b.StartTimer()
		readReviewPage(b, s, f)
	}
}
func readReviewPage(b testing.TB, s *Store, f model.IssueFilter) {
	b.Helper()
	page, e := s.ScopedIssues(b.Context(), stateport.IssueScope{Upstreams: []string{"origin"}}, f)
	if e != nil || page.Counts.Open+page.Counts.Closed != 2000 || page.Total != page.Counts.Open || len(page.Issues) != min(20, page.Total) || f.Workspace && !reviewMilestonePage(page.Workspace) {
		b.Fatalf("page: %+v; %v", page, e)
	}
}
func reviewWrite(b testing.TB, s *Store, mode string) {
	b.Helper()
	a := stateport.Action{Actor: "operator"}
	if mode == "after_audit" {
		if _, err := s.UpdateIssue(b.Context(), a, model.IssuePatch{ID: 41, Title: new("review fixture")}); err != nil {
			b.Fatal(err)
		}
	}
	if !strings.HasPrefix(mode, "after_promotion/") {
		return
	}
	var head int64
	if err := s.readers.QueryRowContext(b.Context(), `SELECT id FROM audit_head WHERE singleton=1`).Scan(&head); err != nil {
		b.Fatal(err)
	}
	p := model.Promotion{ID: fmt.Sprint("benchmark-", head), Repo: "origin/team/repo", SourceRunID: "run1", SourceSHA: "sha1", SourceRef: "refs/heads/topic1", TargetRef: "refs/heads/main", ResultSHA: "result1", Actor: a.Actor, Caller: actor.Actor{Identity: a.Actor}}
	if err := s.PreparePromotion(b.Context(), a, p); err != nil {
		b.Fatal(err)
	}
	if err := s.FinishPromotion(b.Context(), a, stateport.PromotionUpdate{ID: p.ID, Revision: 1, Status: model.PromotionPassed}); err != nil {
		b.Fatal(err)
	}
}

// reviewScaleStore multiplies the fixture's promotion and publication history.
func reviewScaleStore(b testing.TB, times int) *Store {
	options := testOptions()
	options.IssueDeliveryBudget = issueDeliveryBudget // The fixture measures the product budget.
	s, err := Create(b.Context(), filepath.Join(b.TempDir(), "state.sqlite"), options)
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = s.Close() })
	a := stateport.Action{Actor: "operator"}
	if err = s.RegisterUpstream(b.Context(), a, stateport.Upstream{Name: "origin", Org: "team", Kind: "git", BaseURL: "https://oberth.ci", KeyName: "source"}); err != nil {
		b.Fatal(err)
	}
	repo, err := s.RegisterRepository(b.Context(), a, "origin/team/repo")
	if err != nil {
		b.Fatal(err)
	}
	tx, err := s.writer.BeginTx(b.Context(), nil)
	if err != nil {
		b.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	statements := 0
	exec := func(query string, args ...any) {
		statements++
		if statements > 2100 {
			b.Fatal("review fixture repeats row-by-row history setup", statements)
		}
		if _, e := tx.ExecContext(b.Context(), query, args...); e != nil {
			b.Fatal(e)
		}
	}
	now := s.options.Clock()
	seedReviewScale(exec, repo, now, times)
	exec(`WITH RECURSIVE n(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM n WHERE i<100000) INSERT INTO audit(actor,action,resource_type,resource_id,details,created_at,previous,hash) SELECT 'operator','read','run',cast(i AS TEXT),'{}',?,'','' FROM n`, now.Format(time.RFC3339Nano))
	exec(`UPDATE audit_head SET id=(SELECT max(id) FROM audit),hash=(SELECT hash FROM audit ORDER BY id DESC LIMIT 1) WHERE singleton=1`)
	if err = tx.Commit(); err != nil {
		b.Fatal(err)
	}
	return s
}

func seedReviewScale(exec func(string, ...any), repo stateport.Repository, now time.Time, times int) {
	for i := 1; i <= 2040; i++ {
		v := model.Issue{ID: int64(i), Revision: 1, Kind: model.IssueManual, Title: "review fixture", Body: strings.Repeat("b", 1024), State: model.IssueOpen, Upstream: "origin", Repo: repo.Canonical, Branch: fmt.Sprintf("refs/heads/topic%d", i-40), CreatedAt: now.Add(-time.Hour), UpdatedAt: now, Milestones: []int64{int64(1 + (i-41+40)%40)}}
		if i <= 40 {
			v.Kind = model.IssueMilestone
			v.Repo = ""
			v.Branch = ""
			v.Milestones = nil
		}
		exec(`INSERT INTO issues(id,revision,upstream,repo,state,value) VALUES(?,1,'origin',?,'open',?)`, i, v.Repo, encode(v))
	}
	exec(fixtureMembershipSQL)
	// Keep every history row; let SQLite expand the fixed model encodings once
	// instead of preparing and marshaling 114,000 individual inserts at scale6.
	exec(`WITH RECURSIVE n(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM n WHERE i<?)
INSERT INTO runs(id,repo_id,ref,status,release,origin,summary,step_count,steps_planned_exact,steps_pending)
SELECT 'run'||i,?,'refs/heads/topic'||i,'passed',0,'{}',json_set(?,'$.commit_sha','sha'||i),0,1,0 FROM n`, 3000*times, repo.ID, encode(map[string]any{"created_at": now, "commit_sha": ""}))
	p := model.Promotion{Repo: repo.Canonical, TargetRef: "refs/heads/main", Status: model.PromotionPassed}
	exec(`WITH RECURSIVE n(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM n WHERE i<?)
INSERT INTO promotions(id,repo_id,revision,status,caller,value)
SELECT 'p'||i,?,1,'passed','{}',json_set(?,'$.id','p'||i,'$.source_run_id','run'||i,
'$.source_ref','refs/heads/topic'||i,'$.source_sha','sha'||i,'$.base_sha','result'||(i-1),'$.result_sha','result'||i) FROM n`, 3000*times, repo.ID, encode(p))
	v := model.Publication{Repo: repo.Canonical, Status: model.PublicationDelivered, Ref: "refs/heads/main", CommitSHA: new("")}
	exec(`WITH RECURSIVE n(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM n WHERE i<?)
INSERT INTO publications(id,repo_id,status,value)
SELECT 'pub'||i,?,'delivered',json_set(?,'$.id','pub'||i,'$.promotion_id','p'||i,
'$.object_sha','result'||i,'$.commit_sha','result'||i) FROM n`, 13000*times, repo.ID, encode(v))
	exec(`UPDATE publications SET value=json_set(value,'$.release',json(?)) WHERE id='pub13000'`, encode(model.ReleaseReceipt{Tag: "v1", CommitSHA: "result3000"}))
}

// At six times the fixture's history a full evidence read can pass the budget.
// A read may then report unknown, but the refresh it started finishes, so the
// next read is complete: after a restart and after a promotion alike.
func TestIssueDeliveryRecoversAtSixTimesReviewScale(t *testing.T) {
	t.Parallel()
	s := reviewScaleStore(t, 6)
	assertReviewScaleHistory(t, s)
	readDelivery(t, s)
	reviewWrite(t, s, "after_promotion/cold")
	readDelivery(t, s)
	// An applied promotion costs its own rows, not the history.
	reviewWrite(t, s, "after_promotion/cold")
	readDelivery(t, s)
	s.issueEvidence.mu.Lock()
	cached := len(s.issueEvidence.state.promotions)
	s.issueEvidence.mu.Unlock()
	if cached != 3000*6+2 {
		t.Fatal("promotions were not applied one by one", cached)
	}
	fresh, err := Open(t.Context(), s.path, s.options)
	requireOK(t, err)
	t.Cleanup(func() { _ = fresh.Close() })
	readDelivery(t, fresh)
}

func readDelivery(t *testing.T, s *Store) {
	t.Helper()
	read := func() string {
		got, err := s.IssueDelivery(t.Context(), stateport.IssueScope{Upstreams: []string{"origin"}}, []int64{41})
		requireOK(t, err)
		return got[41]
	}
	got := read()
	if got == "unknown" {
		// The refresh this read started publishes without it; the next read uses it.
		s.issueEvidence.mu.Lock()
		run := s.issueEvidence.run
		s.issueEvidence.mu.Unlock()
		if run != nil {
			<-run.done
		}
		got = read()
	}
	if got != "released" {
		t.Fatalf("delivery %q after the refresh, want released", got)
	}
}

func assertReviewScaleHistory(t *testing.T, s *Store) {
	t.Helper()
	for table, want := range map[string]int{"issues": 2040, "runs": 18000, "promotions": 18000, "publications": 78000} {
		var count int
		requireOK(t, s.readers.QueryRowContext(t.Context(), "SELECT count(*) FROM "+table).Scan(&count))
		if count != want {
			t.Fatal("review fixture lost its full history", table, count, want)
		}
	}
	var audit int
	requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT count(*) FROM audit WHERE action='read'`).Scan(&audit))
	if audit != 100000 {
		t.Fatal("review fixture lost unrelated audit history", audit)
	}
	var raw string
	var promotion model.Promotion
	requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT value FROM promotions WHERE id='p18000'`).Scan(&raw))
	requireOK(t, json.Unmarshal([]byte(raw), &promotion))
	want := model.Promotion{ID: "p18000", Repo: "origin/team/repo", SourceRunID: "run18000", SourceRef: "refs/heads/topic18000", SourceSHA: "sha18000", TargetRef: "refs/heads/main", BaseSHA: "result17999", ResultSHA: "result18000", Status: model.PromotionPassed}
	if !reflect.DeepEqual(promotion, want) {
		t.Fatal("bulk fixture changed the promotion chain", promotion, want)
	}
	for _, i := range []int{1, 13000, 78000} {
		var got model.Publication
		requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT value FROM publications WHERE id=?`, fmt.Sprint("pub", i)).Scan(&raw))
		requireOK(t, json.Unmarshal([]byte(raw), &got))
		want := model.Publication{ID: fmt.Sprint("pub", i), Repo: "origin/team/repo", Status: model.PublicationDelivered, Ref: "refs/heads/main", PromotionID: fmt.Sprint("p", i), ObjectSHA: fmt.Sprint("result", i), CommitSHA: new(fmt.Sprint("result", i))}
		if i == 13000 {
			want.Release = &model.ReleaseReceipt{Tag: "v1", CommitSHA: "result3000"}
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatal("bulk fixture changed publication evidence", got, want)
		}
	}
}

func reviewMilestonePage(w *model.IssueWorkspace) bool {
	return len(w.Milestones) == 20 && w.Total == 40
}
