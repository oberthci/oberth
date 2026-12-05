package store

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

// The review fixture includes unrelated audit history and publications as well
// as actual delivery for every issue. Both list modes include counts and cursors.
func BenchmarkIssueWorkspaceReviewScale(b *testing.B) {
	s := reviewScaleStore(b)
	for _, web := range []bool{false, true} {
		name := "issue_list"
		if web {
			name = "web_list"
		}
		b.Run(name, func(b *testing.B) {
			f := model.IssueFilter{State: "open", Limit: 20, Workspace: web}
			for b.Loop() {
				page, e := s.ScopedIssues(b.Context(), stateport.IssueScope{Upstreams: []string{"origin"}}, f)
				if e != nil || page.DeliveryIncomplete || page.Total != 2000 || page.Counts.Released != 2000 || len(page.Issues) != 20 || web && len(page.Workspace.Milestones) != 40 {
					b.Fatalf("page: %+v; %v", page, e)
				}
			}
		})
	}
}

func reviewScaleStore(b *testing.B) *Store {
	s, err := Create(b.Context(), filepath.Join(b.TempDir(), "state.sqlite"), testOptions())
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
	exec := func(query string, args ...any) {
		if _, e := tx.ExecContext(b.Context(), query, args...); e != nil {
			b.Fatal(e)
		}
	}
	now := s.options.Clock()
	seedReviewScale(exec, repo, now)
	exec(`WITH RECURSIVE n(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM n WHERE i<100000) INSERT INTO audit(actor,action,resource_type,resource_id,details,created_at,previous,hash) SELECT 'operator','read','run',cast(i AS TEXT),'{}',?,'','' FROM n`, now.Format(time.RFC3339Nano))
	if err = tx.Commit(); err != nil {
		b.Fatal(err)
	}
	return s
}

func seedReviewScale(exec func(string, ...any), repo stateport.Repository, now time.Time) {
	for i := 1; i <= 2040; i++ {
		v := model.Issue{ID: int64(i), Revision: 1, Kind: model.IssueManual, Title: "review fixture", Body: strings.Repeat("b", 1024), State: model.IssueOpen, WorkStatus: model.IssueTodo, Upstream: "origin", Repo: repo.Canonical, Branch: fmt.Sprintf("refs/heads/topic%d", i-40), CreatedAt: now.Add(-time.Hour), UpdatedAt: now, Milestone: new(int64(1 + (i-41+40)%40))}
		if i <= 40 {
			v.Kind = model.IssueMilestone
			v.Repo = ""
			v.Branch = ""
			v.Milestone = nil
		}
		exec(`INSERT INTO issues(id,revision,upstream,repo,state,value) VALUES(?,1,'origin',?,'open',?)`, i, v.Repo, encode(v))
	}
	for i := 1; i <= 3000; i++ {
		run, sha, ref := fmt.Sprint("run", i), fmt.Sprint("sha", i), fmt.Sprint("refs/heads/topic", i)
		exec(`INSERT INTO runs(id,repo_id,ref,status,release,origin,summary,step_count,steps_planned_exact,steps_pending) VALUES(?,?,?,'passed',0,'{}',?,0,1,0)`, run, repo.ID, ref, encode(map[string]any{"created_at": now, "commit_sha": sha}))
		p := model.Promotion{ID: fmt.Sprint("p", i), Repo: repo.Canonical, SourceRunID: run, SourceRef: ref, SourceSHA: sha, TargetRef: "refs/heads/main", BaseSHA: fmt.Sprint("result", i-1), ResultSHA: fmt.Sprint("result", i), Status: model.PromotionPassed}
		exec(`INSERT INTO promotions(id,repo_id,revision,status,caller,value) VALUES(?,?,1,'passed','{}',?)`, p.ID, repo.ID, encode(p))
	}
	for i := 1; i <= 13000; i++ {
		v := model.Publication{ID: fmt.Sprint("pub", i), Repo: repo.Canonical, Status: model.PublicationDelivered, Ref: "refs/heads/main", PromotionID: fmt.Sprint("p", i), ObjectSHA: fmt.Sprint("result", i), CommitSHA: new(fmt.Sprint("result", i))}
		if i == 13000 {
			v.Release = &model.ReleaseReceipt{Tag: "v1", CommitSHA: "result3000"}
		}
		exec(`INSERT INTO publications(id,repo_id,status,value) VALUES(?,?,'delivered',?)`, v.ID, repo.ID, encode(v))
	}
}
