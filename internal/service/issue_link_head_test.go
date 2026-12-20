package service_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/gitport"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/store"
	"github.com/oberthci/oberth/internal/testdb"
)

func TestIssueExplicitLinkCurrentHead(t *testing.T) {
	for _, moved := range []bool{false, true} {
		name := "still_released"
		if moved {
			name = "moved_without_run"
		}
		t.Run(name, func(t *testing.T) {
			p := people(t)
			seedWorkspacePromotion(t, p, "released", true)
			p.f.offset.Add(int64(time.Hour))
			actual := strings.Repeat("b", 40)
			if moved {
				actual = strings.Repeat("c", 40)
			}
			reads := 0
			p.f.git.Resolve = func(_ context.Context, _ string, ref string) (gitport.Ref, error) {
				reads++
				return gitport.Ref{Name: ref, ObjectSHA: actual, CommitSHA: actual}, nil
			}
			v := createWorkspace(t, p, apicontract.IssueCreateArgs{Title: "head check", Repo: repository})
			call, err := p.f.s.PrepareIssueUpdate(t.Context(), workerCaller(), apicontract.IssueUpdateArgs{ID: v.ID, Branch: new("released")})
			got, err := execute(t.Context(), call, err)
			if err != nil {
				t.Fatal(err)
			}
			want := model.IssueClosed
			if moved {
				want = model.IssueOpen
			}
			if got.Issue.State != want {
				t.Fatalf("actual head=%s; state=%s want=%s released_in=%q live-ref reads=%d", actual, got.Issue.State, want, got.Issue.ReleasedIn, reads)
			}
			if reads != 1 {
				t.Fatalf("live-ref reads=%d want=1", reads)
			}
		})
	}
}

func TestIssueExplicitLinkReleaseCommitOnMain(t *testing.T) {
	t.Parallel()
	for _, branch := range []string{"main", "equivalent"} {
		t.Run(branch, func(t *testing.T) {
			t.Parallel()
			checkLinkedReleaseCommit(t, branch)
		})
	}
}
func checkLinkedReleaseCommit(t *testing.T, branch string) {
	t.Helper()
	p := people(t)
	seedWorkspacePromotion(t, p, "released", true)
	p.f.offset.Add(int64(time.Hour))
	b := batch(t)
	id := branch + "-head"
	sha := strings.Repeat("b", 40)
	b.ReceiveID = id
	b.Runs[0].Request.ReceiveID = id
	b.Runs[0].Request.Ref = "refs/heads/" + branch
	b.Runs[0].Request.ObjectSHA = sha
	b.Runs[0].Request.CommitSHA = &sha
	b.Runs[0].Prepared = landedAdmission(t, id, b.Runs[0].Request)
	b.Runs[0].Actions = nil
	b.Runs[0].Events = nil
	b.Received = []model.CIRequest{b.Runs[0].Request.Clone()}
	if _, err := p.state.AcceptBatch(t.Context(), b); err != nil {
		t.Fatal(err)
	}
	p.f.git.Resolve = func(_ context.Context, _ string, ref string) (gitport.Ref, error) {
		return gitport.Ref{Name: ref, ObjectSHA: sha, CommitSHA: sha}, nil
	}
	v := createWorkspace(t, p, apicontract.IssueCreateArgs{Title: "already released main", Repo: repository})
	call, err := p.f.s.PrepareIssueUpdate(t.Context(), workerCaller(), apicontract.IssueUpdateArgs{ID: v.ID, Branch: &branch})
	got, err := execute(t.Context(), call, err)
	if err != nil {
		t.Fatal(err)
	}
	if got.Issue.State != model.IssueClosed {
		t.Fatalf("main head equals delivered release commit; state=%s want=closed released_in=%q", got.Issue.State, got.Issue.ReleasedIn)
	}
	assertLinkedReleaseDelivery(t, p, v.ID)
	assertLinkedReleaseList(t, p, v.ID)
}
func assertLinkedReleaseDelivery(t *testing.T, p *peopleFixture, id int64) {
	t.Helper()
	delivery, err := p.state.IssueDelivery(t.Context(), stateport.IssueScope{Upstreams: []string{"origin"}}, []int64{id})
	if err != nil || delivery[id] != "released" {
		t.Fatalf("accepted delivery=%v err=%v", delivery, err)
	}
	fresh, err := store.Open(t.Context(), p.path, testdb.Options(p.f.c.Now))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := fresh.Close(); err != nil {
			t.Error(err)
		}
	})
	restored, err := fresh.IssueDelivery(t.Context(), stateport.IssueScope{Upstreams: []string{"origin"}}, []int64{id})
	if err != nil || restored[id] != "released" {
		t.Fatal("fresh read lost acceptance", restored, err)
	}
	hidden, err := fresh.IssueDelivery(t.Context(), stateport.IssueScope{Upstreams: []string{"private"}}, []int64{id})
	if err != nil || len(hidden) != 0 {
		t.Fatal("acceptance escaped scope", hidden, err)
	}
}
func assertLinkedReleaseList(t *testing.T, p *peopleFixture, id int64) {
	t.Helper()
	page := workspaceRead(t, p, apicontract.IssueListArgs{State: "all"})
	found := false
	for _, issue := range page.Issues {
		if issue.ID == id {
			found = true
			if issue.State != model.IssueClosed || issue.View != model.IssueViewClosed {
				t.Fatal("list lost the release closure", issue)
			}
		}
	}
	if !found {
		t.Fatal("linked issue missing from list")
	}
}

func TestIssueExplicitLinkRechecksReceivedHead(t *testing.T) {
	p := people(t)
	seedWorkspacePromotion(t, p, "released", true)
	p.f.offset.Add(int64(time.Hour))
	v := createWorkspace(t, p, apicontract.IssueCreateArgs{Title: "head changes during link", Repo: repository})
	call, err := p.f.s.PrepareIssueUpdate(t.Context(), workerCaller(), apicontract.IssueUpdateArgs{ID: v.ID, Branch: new("released")})
	p.f.git.Resolve = func(ctx context.Context, _ string, ref string) (gitport.Ref, error) {
		q := batch(t).Runs[0].Request.Clone()
		q.ReceiveID, q.Ref, q.ObjectSHA = "receive-during-link", ref, strings.Repeat("c", 40)
		q.PreviousSHA, q.CommitSHA = strings.Repeat("b", 40), new(q.ObjectSHA)
		if _, err := p.state.AcceptBatch(ctx, stateport.BatchAcceptance{ReceiveID: q.ReceiveID, Repository: q.Repo, Actor: q.Actor, Received: []model.CIRequest{q}}); err != nil {
			t.Fatal(err)
		}
		return gitport.Ref{Name: ref, ObjectSHA: q.PreviousSHA, CommitSHA: q.PreviousSHA}, nil
	}
	got, err := execute(t.Context(), call, err)
	if err != nil || got.Issue.State != model.IssueOpen {
		t.Fatal("stale observation accepted", got, err)
	}
}

func TestIssueOrdinaryEditsDoNotResolveOrAcceptEarlierRelease(t *testing.T) {
	p := people(t)
	seedWorkspacePromotion(t, p, "released", true)
	p.f.offset.Add(int64(time.Hour))
	p.f.git.Resolve = func(context.Context, string, string) (gitport.Ref, error) {
		t.Fatal("ordinary edit resolved Git")
		return gitport.Ref{}, nil
	}
	v := createWorkspace(t, p, apicontract.IssueCreateArgs{Title: "new work", Repo: repository, Branch: "released"})
	call, err := p.f.s.PrepareIssueUpdate(t.Context(), workerCaller(), apicontract.IssueUpdateArgs{ID: v.ID, Title: new("ordinary title")})
	updated, err := execute(t.Context(), call, err)
	if err != nil || updated.Issue.State != model.IssueOpen {
		t.Fatal("title accepted release", updated, err)
	}
	note, err := p.f.s.PrepareIssueAppend(t.Context(), workerCaller(), apicontract.IssueAppendArgs{ID: v.ID, Text: "ordinary note"})
	appended, err := execute(t.Context(), note, err)
	if err != nil || appended.Issue.State != model.IssueOpen || !strings.Contains(appended.Issue.Body, "ordinary note") {
		t.Fatal("append accepted release", appended, err)
	}
}
