package store

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

// Measure JSON scans with 5,000 issues (1 KiB bodies), 50 child milestones,
// half the issues closed and half labelled. No workspace index is installed.
func BenchmarkIssueWorkspaceFiveThousand(b *testing.B) {
	s := workspaceBenchmarkStore(b)
	scope := stateport.IssueScope{Upstreams: []string{"origin"}}
	for _, test := range []struct {
		name   string
		filter model.IssueFilter
		total  int
	}{
		{"default", model.IssueFilter{}, 5000},
		{"milestone", model.IssueFilter{Milestone: 1}, 5000},
		{"label", model.IssueFilter{Label: "ready"}, 2500},
		{"milestone_label", model.IssueFilter{Milestone: 1, Label: "ready"}, 2500},
	} {
		b.Run(test.name, func(b *testing.B) {
			test.filter.State, test.filter.Limit = "all", 50
			b.ReportAllocs()
			for b.Loop() {
				page, err := s.ScopedIssues(b.Context(), scope, test.filter)
				if err != nil || len(page.Issues) != 50 || page.Total != test.total || page.Counts.Open+page.Counts.Closed != test.total {
					b.Fatal("workspace page", page.Counts, page.Total, err)
				}
			}
		})
	}
	benchmarkWorkspaceWrites(b, s)
}

func benchmarkWorkspaceWrites(b *testing.B, s *Store) {
	b.Run("children", func(b *testing.B) {
		tx, err := s.writer.BeginTx(b.Context(), nil)
		if err != nil {
			b.Fatal(err)
		}
		defer func() { _ = tx.Rollback() }()
		child := model.Issue{ID: 2, Kind: model.IssueMilestone, Upstream: "origin"}
		b.ReportAllocs()
		for b.Loop() {
			found, err := checkMilestoneChildren(b.Context(), tx, child)
			if err != nil || found {
				b.Fatal("children check", found, err)
			}
		}
	})
	b.Run("metadata_edit", func(b *testing.B) {
		patch := model.IssuePatch{ID: 1, Body: new("updated")}
		b.ReportAllocs()
		for b.Loop() {
			if _, err := s.UpdateIssue(b.Context(), stateport.Action{Actor: "operator"}, patch); err != nil {
				b.Fatal(err)
			}
			if *patch.Body == "updated" {
				*patch.Body = "description"
			} else {
				*patch.Body = "updated"
			}
		}
	})
}

func workspaceBenchmarkStore(b *testing.B) *Store {
	b.Helper()
	s, err := Create(b.Context(), filepath.Join(b.TempDir(), "state.sqlite"), testOptions())
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = s.Close() })
	tx, err := s.writer.BeginTx(b.Context(), nil)
	if err != nil {
		b.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	for id := int64(1); id <= 5051; id++ {
		v := model.Issue{ID: id, Revision: 1, Kind: model.IssueManual, Title: "task", Body: strings.Repeat("b", 1024),
			Upstream: "origin", State: model.IssueOpen, WorkStatus: model.IssueWorkStatus(""), CreatedAt: testOptions().Clock(), UpdatedAt: testOptions().Clock()}
		if id <= 51 {
			v.Kind, v.Milestones = model.IssueMilestone, []int64{1}
		} else {
			v.Milestones = []int64{2 + id%50}
			if id%2 == 0 {
				v.Labels = []string{"ready"}
				v.State, v.ClosedAt = model.IssueClosed, new(testOptions().Clock())
			}
		}
		if id == 1 {
			v.Milestones = nil
		}
		_, err := tx.ExecContext(b.Context(), `INSERT INTO issues(id,revision,upstream,repo,state,value) VALUES(?,?,?,?,?,?)`, id, v.Revision, v.Upstream, v.Repo, v.State, encode(v))
		if err != nil {
			b.Fatal(err)
		}
	}
	seedFixtureMemberships(b, tx)
	if err := tx.Commit(); err != nil {
		b.Fatal(err)
	}
	return s
}
