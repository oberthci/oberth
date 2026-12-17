package store

import (
	"bytes"
	"path/filepath"
	"reflect"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stateport/contracttest"
	"testing"
)

func TestIssueMilestones(t *testing.T) {
	t.Parallel()
	contracttest.IssueMilestones(t, testStore(t))
}

func TestIssueWorkspaceBackupRoundTrip(t *testing.T) {
	t.Parallel()
	s := testStore(t)
	a := stateport.Action{Actor: "operator"}
	root, err := s.CreateIssue(t.Context(), a, model.Issue{Kind: model.IssueMilestone, Title: "release", ShortTitle: "Release name", Due: "2026-12-31", Labels: []string{"ready"}})
	requireOK(t, err)
	other, err := s.CreateIssue(t.Context(), a, model.Issue{Kind: model.IssueMilestone, Title: "Second grouping", Upstream: "origin"})
	requireOK(t, err)
	child, err := s.CreateIssue(t.Context(), a, model.Issue{Kind: model.IssueManual, Title: "task", ShortTitle: "Task name", Upstream: "origin", Milestones: []int64{root.ID, other.ID}, Labels: []string{"verified"}})
	requireOK(t, err)
	var archive bytes.Buffer
	options := stateport.Options{Protocol: testOptions().Protocol, Schema: Schema}
	_, err = s.Snapshot(t.Context(), options, &archive)
	requireOK(t, err)
	b, err := NewBackup(s.path)
	requireOK(t, err)
	destination := filepath.Join(t.TempDir(), "restored.sqlite")
	_, err = b.Restore(t.Context(), stateport.RestoreRequest{Options: options, Destination: destination}, bytes.NewReader(archive.Bytes()))
	requireOK(t, err)
	restored, err := Open(t.Context(), destination, testOptions())
	requireOK(t, err)
	defer func() { requireOK(t, restored.Close()) }()
	for _, want := range []model.Issue{root, other, child} {
		got, err := restored.Issue(t.Context(), want.ID)
		requireOK(t, err)
		if !reflect.DeepEqual(got, want) {
			t.Fatal("backup changed workspace", got, want)
		}
	}
	page, err := restored.ScopedIssues(t.Context(), stateport.IssueScope{Global: true}, model.IssueFilter{Milestone: root.ID, Label: "verified", Limit: 10})
	requireOK(t, err)
	if page.Total != 1 || page.Issues[0].ID != child.ID {
		t.Fatal("restored JSON lost link", page)
	}
}

func TestMilestoneMetadataEditsDoNotScanChildren(t *testing.T) {
	t.Parallel()
	s := testStore(t)
	a := stateport.Action{Actor: "operator"}
	root, err := s.CreateIssue(t.Context(), a, model.Issue{Kind: model.IssueMilestone, Title: "release", Upstream: "origin"})
	requireOK(t, err)
	child, err := s.CreateIssue(t.Context(), a, model.Issue{Kind: model.IssueManual, Title: "task", Upstream: "origin", Milestones: []int64{root.ID}})
	requireOK(t, err)
	// An invalid JSON row makes any child scan fail, exposing unnecessary reads.
	_, err = s.writer.ExecContext(t.Context(), `UPDATE issues SET value='invalid JSON' WHERE id=?`, child.ID)
	requireOK(t, err)
	for _, patch := range []model.IssuePatch{
		{ID: root.ID, Title: new("renamed")},
		{ID: root.ID, Body: new("description"), Labels: []string{"ready"}, Due: new("2026-12-31")},
		{ID: root.ID, Upstream: &root.Upstream, Milestones: []int64{}},
	} {
		_, err := s.UpdateIssue(t.Context(), a, patch)
		requireOK(t, err)
	}
	if _, err := s.UpdateIssue(t.Context(), a, model.IssuePatch{ID: root.ID, Upstream: new("other")}); err == nil {
		t.Fatal("graph edit did not check children")
	}
}

func TestMilestoneTotalsMatchScan(t *testing.T) {
	t.Parallel()
	s := testStore(t)
	a := stateport.Action{Actor: "operator"}
	for _, kind := range []model.IssueKind{model.IssueManual, model.IssueMilestone, model.IssueCI} {
		_, err := s.CreateIssue(t.Context(), a, model.Issue{Kind: kind, Title: "row", Upstream: "origin"})
		requireOK(t, err)
	}
	for _, kind := range []model.IssueKind{"", model.IssueMilestone, model.IssueManual, model.IssueCI} {
		requireTotalsMatchScan(t, s, repositoryIssueScope(nil), model.IssueFilter{Kind: kind, Limit: 10})
	}
}

func TestMilestoneConcurrentCycleRefused(t *testing.T) {
	t.Parallel()
	s := testStore(t)
	a := stateport.Action{Actor: "operator"}
	one, err := s.CreateIssue(t.Context(), a, model.Issue{Kind: model.IssueMilestone, Title: "one"})
	requireOK(t, err)
	two, err := s.CreateIssue(t.Context(), a, model.Issue{Kind: model.IssueMilestone, Title: "two"})
	requireOK(t, err)
	start, results := make(chan struct{}), make(chan error, 2)
	for _, patch := range []model.IssuePatch{{ID: one.ID, Milestones: []int64{two.ID}}, {ID: two.ID, Milestones: []int64{one.ID}}} {
		go func() {
			<-start
			_, err := s.UpdateIssue(t.Context(), a, patch)
			results <- err
		}()
	}
	close(start)
	first, second := <-results, <-results
	if (first == nil) == (second == nil) {
		t.Fatal("concurrent links did not serialize", first, second)
	}
}

func TestMilestoneCompletion(t *testing.T) { contracttest.MilestoneCompletion(t, testStore(t)) }

func TestMilestoneCompletionFactUsesClosure(t *testing.T) {
	f := issueFact{state: "closed", closedAt: "2026-11-10T12:00:00Z", updatedAt: "2026-11-12T12:00:00Z"}
	at, err := f.closingTime()
	requireOK(t, err)
	if at == nil || at.Format(time.RFC3339) != f.closedAt {
		t.Fatal("later edits changed completion order", at)
	}
	f.state = "open"
	at, err = f.closingTime()
	requireOK(t, err)
	if at != nil {
		t.Fatal("reopened issue still counts as closed", at)
	}
}
