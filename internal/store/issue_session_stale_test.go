package store

import (
	"fmt"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestExpiredLeaseNotKeptBySessionSibling(t *testing.T) {
	s := testStore(t)
	now := s.options.Clock()
	s.options.Clock = func() time.Time { return now }
	expired, working := manualIssue(t, s), manualIssue(t, s)
	working.Repo = "origin/team/second"
	_, _ = accepted(t, s, "bootstrap")
	_, err := s.RegisterRepository(t.Context(), stateport.Action{Actor: "operator"}, working.Repo)
	requireOK(t, err)
	_, err = s.writer.ExecContext(t.Context(), `UPDATE issues SET repo=?,value=json_set(value,'$.repo',?) WHERE id=?`, working.Repo, working.Repo, working.ID)
	requireOK(t, err)
	holder := stateport.Action{Actor: "operator", IssueSession: model.IssueSession{Agent: "lane", Host: "node"}}
	for _, v := range []model.Issue{expired, working} {
		requireOK(t, s.ChangeIssueLock(t.Context(), holder, stateport.IssueLockRequest{ID: v.ID, Owner: holder.Actor, Agent: "lane", Display: model.IssueLockDisplay{Host: "node"}}))
	}
	for _, v := range []model.Issue{expired, working} {
		r, _ := accepted(t, s, fmt.Sprintf("run-%d", v.ID))
		_, err := s.writer.ExecContext(t.Context(), `UPDATE runs SET repo_id=(SELECT id FROM repositories WHERE canonical=?),ref=?,origin=json_set(origin,'$.actor',?,'$.trigger','branch') WHERE id=?`, v.Repo, fmt.Sprintf("refs/heads/fix/%d-work", v.ID), holder.Actor, r.ID)
		requireOK(t, err)
		if v.ID == expired.ID {
			_, err = s.writer.ExecContext(t.Context(), `UPDATE runs SET status='passed' WHERE id=?`, r.ID)
			requireOK(t, err)
		}
	}
	now = now.Add(48 * time.Hour)
	for _, v := range []model.Issue{expired, working} {
		got, err := s.ScopedIssue(t.Context(), stateport.IssueScope{}, v.ID)
		requireOK(t, err)
		want := v.ID == working.ID
		if got.Lock.RunLive != want || got.Lock.Live(now) != want {
			t.Errorf("issue %d: RunLive=%t Live=%t want %t; run=%q", v.ID, got.Lock.RunLive, got.Lock.Live(now), want, got.Lock.RunID)
		}
		err = s.CloseIssue(t.Context(), stateport.Action{Actor: "reviewer"}, stateport.IssueClose{ID: v.ID, Revision: v.Revision})
		if want {
			requireCode(t, err, publicerr.Conflict)
		} else {
			requireOK(t, err)
		}
	}
}

func TestIssueLeaseHiddenCoveringRunStillHolds(t *testing.T) {
	s := testStore(t)
	now := s.options.Clock()
	s.options.Clock = func() time.Time { return now }
	v := manualIssue(t, s)
	hidden := "origin/team/hidden"
	r, _ := accepted(t, s, "hidden-covering")
	_, err := s.RegisterRepository(t.Context(), stateport.Action{Actor: "operator"}, hidden)
	requireOK(t, err)
	requireOK(t, s.ChangeIssueLock(t.Context(), stateport.Action{Actor: "operator"}, stateport.IssueLockRequest{ID: v.ID, Owner: "operator", Branches: []string{hidden + ":topic"}}))
	_, err = s.writer.ExecContext(t.Context(), `UPDATE runs SET repo_id=(SELECT id FROM repositories WHERE canonical=?),ref='refs/heads/topic',origin=json_set(origin,'$.actor','operator','$.trigger','branch') WHERE id=?`, hidden, r.ID)
	requireOK(t, err)
	now = now.Add(48 * time.Hour)
	got, err := s.ScopedIssue(t.Context(), stateport.IssueScope{Upstreams: []string{v.Repo}}, v.ID)
	requireOK(t, err)
	if !got.Lock.RunLive || !got.Lock.Live(now) || got.Lock.RunID != "" || got.Lock.AgentRun != nil {
		t.Fatal("hidden covering run lost fence or leaked details", got.Lock)
	}
	requireCode(t, s.CloseIssue(t.Context(), stateport.Action{Actor: "reviewer"}, stateport.IssueClose{ID: v.ID, Revision: v.Revision}), publicerr.Conflict)
}
