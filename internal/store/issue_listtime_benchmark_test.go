package store

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func listTimeStore(t testing.TB) *Store {
	t.Helper()
	s, err := Create(t.Context(), filepath.Join(t.TempDir(), "state.sqlite"), testOptions())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	tx, err := s.writer.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	now := s.options.Clock()
	for id := int64(1); id <= 2100; id++ {
		v := listTimeIssue(id, now)
		if _, err = tx.ExecContext(t.Context(), `INSERT INTO issues(id,revision,upstream,repo,state,value) VALUES(?,1,?,?,?,?)`, id, v.Upstream, v.Repo, v.State, encode(v)); err != nil {
			t.Fatal(err)
		}
		lock := model.IssueLock{Owner: "invented-worker", Agent: fmt.Sprint("lane", id%12), Host: "node", AcquiredAt: now.Add(-4 * time.Hour), ExpiresAt: now.Add(time.Hour)}
		ended := id%5 != 0 || id%2 == 0
		if ended {
			lock.EndedAt = new(now.Add(-time.Hour))
		}
		if _, err = tx.ExecContext(t.Context(), `INSERT INTO issue_leases(issue_id,value,released,observed) VALUES(?,?,?,?)`, id, encode(lock), ended, !ended); err != nil {
			t.Fatal(err)
		}
	}
	seedFixtureMemberships(t, tx)
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	return s
}

func BenchmarkListTime(b *testing.B) {
	for _, kind := range []string{"default", "open", "closed", "repository", "workspace-open", "workspace-all", "working", "merged"} {
		for _, mode := range []string{"after-commit", "cached"} {
			b.Run(kind+"/"+mode, func(b *testing.B) {
				benchmarkListTime(b, kind, mode)
			})
		}
	}
}

func listTimeIssue(id int64, now time.Time) model.Issue {
	state := model.IssueClosed
	if id%5 == 0 {
		state = model.IssueOpen
	}
	v := model.Issue{ID: id, Revision: 1, Kind: model.IssueManual, Title: fmt.Sprintf("Invented task %d", id), Body: strings.Repeat("Invented description. ", 800), State: state, Upstream: "origin", Repo: "origin/team/repo", CreatedAt: now.Add(-48 * time.Hour), UpdatedAt: now.Add(-time.Hour), Milestones: []int64{2091 + id%10}}
	if id%4 == 0 {
		v.Repo = "origin/team/other"
	}
	if state == model.IssueOpen {
		v.WorkStatus = []model.IssueWorkStatus{"", "review", "waiting"}[id%3]
		if v.WorkStatus == "waiting" {
			v.WaitingReason = "Needs an invented input"
		}
	}
	if id > 2090 {
		v.Kind = model.IssueMilestone
		v.Milestones = nil
		v.Repo = ""
		v.State = model.IssueOpen
	}
	return v
}

func listTimeFilter(kind string) model.IssueFilter {
	f := model.IssueFilter{Limit: 50}
	switch kind {
	case "open":
		f.State = "open"
	case "closed":
		f.State = "closed"
	case "repository":
		f.Repo = "origin/team/repo"
	case "workspace-open":
		f.State = "open"
		f.Workspace = true
	case "workspace-all":
		f.State = "all"
		f.Workspace = true
	case "working":
		f.View = "working"
	case "merged":
		f.View = "merged"
	}
	return f
}

func benchmarkListTime(b *testing.B, kind, mode string) {
	s := listTimeStore(b)
	f := listTimeFilter(kind)
	scope := stateport.IssueScope{Upstreams: []string{"origin"}}
	if _, err := s.ScopedIssues(b.Context(), scope, f); err != nil {
		b.Fatal(err)
	}
	for b.Loop() {
		if mode == "after-commit" {
			b.StopTimer()
			err := s.change(b.Context(), mutation{"benchmark", "listtime.touch", "issue", "", nil}, func(*sql.Tx) error { return nil })
			if err != nil {
				b.Fatal(err)
			}
			b.StartTimer()
		}
		if _, err := s.ScopedIssues(b.Context(), scope, f); err != nil {
			b.Fatal(err)
		}
	}
}
