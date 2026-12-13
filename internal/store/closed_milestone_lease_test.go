package store

import (
	"bytes"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestClosedMilestoneLeaseAcrossReads(t *testing.T) {
	for _, order := range []string{"claim-close", "close-claim"} {
		t.Run(order, func(t *testing.T) {
			s := testStore(t)
			a := stateport.Action{Actor: "operator", IssueSession: model.IssueSession{Agent: "lane", Host: "review"}}
			issue, err := s.CreateIssue(t.Context(), a, model.Issue{Kind: model.IssueMilestone, Title: "closed milestone", Upstream: "origin"})
			requireOK(t, err)
			claim := func() {
				requireOK(t, s.ChangeIssueLock(t.Context(), a, stateport.IssueLockRequest{ID: issue.ID, Owner: a.Actor, Agent: "lane", Display: model.IssueLockDisplay{Host: "review"}}))
			}
			if order == "claim-close" {
				claim()
			}
			requireOK(t, s.CloseIssue(t.Context(), a, stateport.IssueClose{ID: issue.ID, Revision: issue.Revision}))
			if order == "close-claim" {
				claim()
			}
			checkClosedMilestoneReads(t, s, issue.ID)
			for _, history := range []bool{false, true} {
				var snapshot bytes.Buffer
				options := stateport.Options{Protocol: testOptions().Protocol, Schema: Schema, WithHistory: history}
				_, err = s.Snapshot(t.Context(), options, &snapshot)
				requireOK(t, err)
				backup, err := NewBackup(s.path)
				requireOK(t, err)
				dest := filepath.Join(t.TempDir(), "restored.sqlite")
				_, err = backup.Restore(t.Context(), stateport.RestoreRequest{Options: options, Destination: dest}, bytes.NewReader(snapshot.Bytes()))
				requireOK(t, err)
				restored, err := Open(t.Context(), dest, testOptions())
				requireOK(t, err)
				checkClosedMilestoneReads(t, restored, issue.ID)
				requireOK(t, restored.Close())
			}
		})
	}
}

func checkClosedMilestoneReads(t *testing.T, s *Store, id int64) {
	t.Helper()
	scope := stateport.IssueScope{Upstreams: []string{"origin"}}
	before := independentHead(t, s.readers)
	var rawBefore, rawAfter string
	requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT value FROM issue_leases WHERE issue_id=?`, id).Scan(&rawBefore))
	detail, err := s.Issue(t.Context(), id)
	requireOK(t, err)
	scoped, err := s.ScopedIssue(t.Context(), scope, id)
	requireOK(t, err)
	rows, err := s.Issues(t.Context(), nil, model.IssueFilter{Kind: model.IssueMilestone, State: "all", Limit: 10})
	requireOK(t, err)
	page, err := s.ScopedIssues(t.Context(), scope, model.IssueFilter{Kind: model.IssueMilestone, State: "all", Limit: 10, Workspace: true})
	requireOK(t, err)
	if len(rows) != 1 || len(page.Issues) != 1 || page.Workspace == nil || len(page.Workspace.Milestones) != 1 {
		t.Fatal("fixture rows missing", rows, page)
	}
	for name, got := range map[string]model.Issue{"detail": detail, "scoped-detail": scoped, "list": rows[0], "scoped-list": page.Issues[0], "workspace": page.Workspace.Milestones[0].Issue} {
		live := got.Lock != nil && got.Lock.Live(s.options.Clock())
		t.Logf("%s: state=%s live=%t lock=%+v last_worker=%+v", name, got.State, live, got.Lock, got.LastWorker)
		if live || !reflect.DeepEqual(got.Lock, detail.Lock) || !reflect.DeepEqual(got.LastWorker, detail.LastWorker) {
			t.Errorf("%s revived or changed a closed milestone lease", name)
		}
	}
	checkClosedMilestoneStats(t, s)
	requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT value FROM issue_leases WHERE issue_id=?`, id).Scan(&rawAfter))
	if rawAfter != rawBefore || independentHead(t, s.readers) != before {
		t.Fatal("reads rewrote facts or lease")
	}
}

func checkClosedMilestoneStats(t *testing.T, s *Store) {
	t.Helper()
	stats, err := s.AssistStats(t.Context(), stateport.AssistStatsFilter{Since: s.options.Clock().Add(-time.Hour), Until: s.options.Clock()})
	requireOK(t, err)
	if stats.Claims == nil {
		t.Fatal("missing claim statistics")
	}
	for source, n := range stats.Claims.LiveBySource {
		if n != 0 {
			t.Errorf("statistics revived %s claim: %d", source, n)
		}
	}
}
