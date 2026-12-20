//go:build linux

package main

import (
	"fmt"
	"testing"

	"github.com/oberthci/oberth/internal/gitcache/gittest"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

// A landing branch is nobody's issue branch: only its commits name the work.
func TestRealReceiveLandingShowsTheIssuesOfItsCommits(t *testing.T) {
	t.Parallel()
	f := composeFixture(t, composeBinary(t))
	f.freshDataDirectory(t)
	f.prepareCommit(t)
	f.prepareAdministrator(t)
	cancel, done := f.run(t)
	defer cancel()
	f.checkStarting(t, done)
	f.waitStarted(t, done)
	f.enrollJoined(t)
	f.bindClient(t)
	named, other := f.landingIssue(t, "named"), f.landingIssue(t, "other")
	c := pushClaimFixture{composedFixture: f, issue: named, ref: "refs/heads/land/trial"}
	c.git.Write(t, "repair", []byte("repair"))
	c.git.CommitFile(t, fmt.Sprintf("Repair the parser (#%d)", named.ID))
	c.push(t, "lane", "-o", "oberth.run=1")
	run := c.waitRun(t, func(r stateport.Run) bool { return r.Ref == c.ref })
	scope := stateport.IssueScope{Upstreams: []string{"origin"}}
	for _, v := range []model.Issue{named, other} {
		got, err := f.owners.c.store.ScopedIssue(t.Context(), scope, v.ID)
		if err != nil {
			t.Fatal(err)
		}
		if want := v.ID == named.ID; got.RunLive != want || (got.RunID == run.ID) != want {
			t.Fatalf("%s issue: run %q, live %t", v.Title, got.RunID, got.RunLive)
		}
	}
}

func (f *composedFixture) landingIssue(t *testing.T, title string) model.Issue {
	t.Helper()
	v, err := f.owners.c.store.CreateIssue(t.Context(), stateport.Action{Actor: "operator"}, model.Issue{Kind: model.IssueManual, Title: title, Upstream: "origin", Repo: gittest.Repository})
	if err != nil {
		t.Fatal(err)
	}
	return v
}
