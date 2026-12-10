package service

import (
	"context"
	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"slices"
	"testing"
	"time"
)

type releaseActivityStore struct {
	IssueStore
	rows []model.IssueActivity
}

func (s releaseActivityStore) IssueActivity(context.Context, stateport.IssueActivityQuery) ([]model.IssueActivity, error) {
	return slices.Clone(s.rows), nil
}

func TestIssueReleaseActivityRequiresRepositoryVisibility(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	s := Service{c: Config{People: People{Issues: releaseActivityStore{rows: []model.IssueActivity{
		{Time: now, Kind: "delivery", Summary: "Released; issue closed", Status: "released"},
		{Time: now, Kind: "note", Summary: "ordinary authored note"},
	}}}}}
	for _, visible := range []bool{false, true} {
		scope := []string{"other"}
		if visible {
			scope = []string{"origin"}
		}
		a := actor.Actor{Identity: "reader", AuthMethod: "key", Scope: scope}
		v := model.Issue{ID: 1, Upstream: "other", Repo: "origin/team/repo", Branch: "topic"}
		if err := s.issueActivity(t.Context(), a, &v, stateport.IssueActivityQuery{All: true, Until: now}); err != nil {
			t.Fatal(err)
		}
		released, note := false, false
		for _, row := range v.Activity {
			released = released || row.Status == "released"
			note = note || row.Kind == "note"
		}
		if released != visible || !note {
			t.Fatal("release activity crossed repository scope or hid authored notes", visible, v.Activity)
		}
	}
}
