//go:build linux

package main

import (
	"fmt"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/client"
	"github.com/oberthci/oberth/internal/gitcache/gittest"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/testwait"
)

type pushClaimFixture struct {
	*composedFixture
	issue model.Issue
	ref   string
}

func TestRealReceivePushClaims(t *testing.T) {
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
	v, err := f.owners.c.store.CreateIssue(t.Context(), stateport.Action{Actor: "operator"}, model.Issue{Kind: model.IssueManual, Title: "receive claim", Repo: gittest.Repository, Upstream: "origin"})
	if err != nil {
		t.Fatal(err)
	}
	c := pushClaimFixture{composedFixture: f, issue: v, ref: fmt.Sprintf("refs/heads/fix/%d-work", v.ID)}
	c.checkDefaultClaim(t)
	first := c.startClaim(t)
	c.renewClaim(t, first)
	c.refuseForeignIssue(t)
	c.endClaim(t, first.Branch)
}

func (c *pushClaimFixture) push(t *testing.T, label string, options ...string) string {
	t.Helper()
	c.git.Write(t, "claim-work", []byte(label+strings.Join(options, " ")))
	c.git.CommitFile(t, "claim work")
	args := append([]string{"-C", c.git.Work, "push"}, options...)
	args = append(args, "oberth", "HEAD:"+c.ref)
	wait, stop := testwait.Context(t)
	defer stop()
	retry := time.NewTicker(100 * time.Millisecond)
	defer retry.Stop()
	for {
		command := exec.CommandContext(t.Context(), c.git.Binary, args...)
		command.Env = []string{"PATH=/usr/bin:/bin", "HOME=/nonexistent", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "OBERTH_AGENT=" + label}
		out, err := command.CombinedOutput()
		if err == nil {
			return string(out)
		}
		// The previous push of this branch may still be on its way upstream.
		if !strings.Contains(string(out), "another push is in progress") {
			t.Fatalf("push failed: %s: %v", out, err)
		}
		select {
		case <-retry.C:
		case <-wait.Done():
			t.Fatalf("publication never ended: %s", out)
		}
	}
}

func (c *pushClaimFixture) startClaim(t *testing.T) model.Issue {
	t.Helper()
	if output := c.push(t, "lane"); !strings.Contains(output, fmt.Sprintf("#%d claimed for 60m", c.issue.ID)) {
		t.Fatal("real helper/receive lost claim line", output)
	}
	first, err := c.owners.c.store.Issue(t.Context(), c.issue.ID)
	if err != nil || first.Lock == nil || first.Lock.Owner != "joined-agent" || first.Lock.Agent != "lane" || first.Branch != c.ref {
		t.Fatal("receive did not write issue lease", first, err)
	}
	checkNativeClaimHost(t, *first.Lock)
	runs, err := c.owners.c.store.Runs(t.Context(), stateport.RunFilter{Limit: 10})
	if err != nil || len(runs) != 0 {
		t.Fatal("parked claim changed existing no-run behavior", runs, err)
	}
	c.claimCount(t, 1)
	return first
}

func (c *pushClaimFixture) renewClaim(t *testing.T, first model.Issue) {
	t.Helper()
	if output := c.push(t, "lane", "-o", "oberth.run=1"); !strings.Contains(output, fmt.Sprintf("#%d claimed for 60m", c.issue.ID)) {
		t.Fatal(output)
	}
	renewed, err := c.owners.c.store.Issue(t.Context(), c.issue.ID)
	if err != nil || !renewed.Lock.ExpiresAt.After(first.Lock.ExpiresAt) || renewed.Lock.AcquiredAt != first.Lock.AcquiredAt {
		t.Fatal("later receive did not renew", renewed, err)
	}
	run := c.waitRun(t, func(r stateport.Run) bool { return r.Origin.WorkflowUID != "" })
	if run.Ref != c.ref || run.Origin.Actor != "joined-agent" {
		t.Fatal("claim changed run attribution", run)
	}
	if output := c.push(t, "other"); !strings.Contains(output, fmt.Sprintf("#%d held; not claimed", c.issue.ID)) {
		t.Fatal("another label stole live claim", output)
	}
	held, err := c.owners.c.store.Issue(t.Context(), c.issue.ID)
	if err != nil || held.Lock.Agent != "lane" || held.Lock.ExpiresAt != renewed.Lock.ExpiresAt {
		t.Fatal("foreign push renewed holder", held, err)
	}
}

func (c *pushClaimFixture) refuseForeignIssue(t *testing.T) {
	t.Helper()
	foreign, err := c.owners.c.store.CreateIssue(t.Context(), stateport.Action{Actor: "operator"}, model.Issue{Kind: model.IssueManual, Title: "private task", Repo: "private/team/secret", Upstream: "private"})
	if err != nil {
		t.Fatal(err)
	}
	c.ref = fmt.Sprintf("refs/heads/fix/%d-work", foreign.ID)
	if output := c.push(t, "lane"); !strings.Contains(output, fmt.Sprintf("#%d no issue access", foreign.ID)) {
		t.Fatal("foreign issue lacked short refusal", output)
	}
	unchanged, err := c.owners.c.store.Issue(t.Context(), foreign.ID)
	if err != nil || unchanged.Lock != nil || unchanged.Branch != "" {
		t.Fatal("cross-repository claim written", unchanged, err)
	}
	c.claimCount(t, 1)
}

func (c *pushClaimFixture) endClaim(t *testing.T, ref string) {
	t.Helper()
	command := exec.CommandContext(t.Context(), c.git.Binary, "-C", c.git.Work, "push", "oberth", ":"+ref)
	command.Env = []string{"PATH=/usr/bin:/bin", "HOME=/nonexistent", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null"}
	if out, err := command.CombinedOutput(); err != nil {
		t.Fatalf("delete: %s: %v", out, err)
	}
	ended, err := c.owners.c.store.Issue(t.Context(), c.issue.ID)
	if err != nil || ended.Lock != nil || ended.LastWorker == nil || ended.LastWorker.EndedAt == nil {
		t.Fatal("real receive deletion retained claim", ended, err)
	}
	c.claimCount(t, 0)
}

func (c *pushClaimFixture) claimCount(t *testing.T, want int) {
	t.Helper()
	page, err := c.owners.c.store.ScopedIssues(t.Context(), stateport.IssueScope{Upstreams: []string{"origin"}}, model.IssueFilter{Limit: 1})
	if err != nil || len(page.LeaseAgents) != want {
		t.Fatal("receive claim count", page.LeaseAgents, err)
	}
}

func (c *pushClaimFixture) checkDefaultClaim(t *testing.T) {
	t.Helper()
	if output := c.push(t, ""); !strings.Contains(output, fmt.Sprintf("#%d claimed for 60m", c.issue.ID)) {
		t.Fatal("default helper lost claim", output)
	}
	got, err := c.owners.c.store.Issue(t.Context(), c.issue.ID)
	if err != nil || got.Lock == nil || got.Lock.Agent != "joined-agent" {
		t.Fatal("default push lost local session", got, err)
	}
	checkNativeClaimHost(t, *got.Lock)
	c.claimCount(t, 1)
	c.endClaim(t, c.ref)
}

func checkNativeClaimHost(t *testing.T, lock model.IssueLock) {
	t.Helper()
	session, err := client.LocalIssueSession("lane")
	if err != nil {
		t.Fatal(err)
	}
	if lock.Host != session.Host || lock.Host == "" {
		t.Fatal("native helper lost local session host", lock)
	}
}
