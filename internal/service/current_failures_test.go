package service_test

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"testing"
	"time"

	apifake "github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestFailureViewsKeepOnlyCurrentRefsAndHistoryStaysComplete(t *testing.T) {
	f, live := currentFailureFixture(t)
	since := live.CreatedAt.Add(-time.Hour).Format(time.RFC3339)
	t.Run("failures", func(t *testing.T) { checkCurrentFailureList(t, f, live) })
	t.Run("counts", func(t *testing.T) { checkCurrentFailureCounts(t, f, since) })
	t.Run("repository", func(t *testing.T) { checkCurrentFailureRepository(t, f) })
	t.Run("history", func(t *testing.T) { checkCurrentFailureHistory(t, f, since) })
}

func currentFailureFixture(t *testing.T) (*fixture, stateport.Run) {
	f := setup(t)
	live := f.seed(stepmodel.RunFailed)
	live.Ref = "refs/heads/live"
	f.store.native.SeedRun(live)
	for i, v := range []struct {
		ref    string
		status stepmodel.RunStatus
	}{
		{"refs/heads/replaced", stepmodel.RunFailed},
		{"refs/heads/replaced", stepmodel.RunPassed},
		{"refs/heads/deleted", stepmodel.RunFailed},
		{"refs/tags/v1", stepmodel.RunFailed},
	} {
		r := live
		r.ID = fmt.Sprintf("%032x", i+1)
		r.Ref = v.ref
		r.Status = v.status
		f.store.native.SeedRun(r)
	}
	req := model.CIRequest{ReceiveID: "delete-branch", Repo: repository, Ref: "refs/heads/deleted", PreviousSHA: head, Actor: caller(), Trigger: model.TriggerBranch}
	_, err := f.store.native.AcceptBatch(t.Context(), stateport.BatchAcceptance{ReceiveID: req.ReceiveID, Repository: repository, Actor: req.Actor, Deletions: []stateport.BranchDeletion{{Request: req, Publication: model.Publication{ID: "delete-branch", Repo: repository, Ref: req.Ref, Actor: req.Actor.Identity, PreviousSHA: new(head)}}}})
	if err != nil {
		t.Fatal(err)
	}
	return f, live
}

func readCurrentFailureView(t *testing.T, f *fixture, path string, out any) {
	t.Helper()
	who := workerCaller()
	who.CredentialID = "test-credential"
	server := serviceHTTPServer(t, f, apifake.NewAuth(who))
	req := httptest.NewRequest("GET", path, nil)
	req.Header.Set("Authorization", "Bearer valid")
	w := httptest.NewRecorder()
	server.Handler().ServeHTTP(w, req)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	if err := json.Unmarshal(w.Body.Bytes(), out); err != nil {
		t.Fatal(err)
	}
}

func checkCurrentFailureList(t *testing.T, f *fixture, live stateport.Run) {
	since := live.CreatedAt.Add(-time.Hour).Format(time.RFC3339)
	var page apicontract.RunPage
	readCurrentFailureView(t, f, "/api/runs?status=failed&latest=true&since="+since, &page)
	if len(page.Runs) != 2 || page.Runs[1].ID != live.ID || page.Runs[0].Ref != "refs/tags/v1" {
		t.Fatal(page)
	}
}

func checkCurrentFailureCounts(t *testing.T, f *fixture, since string) {
	var counts apicontract.RunCounts
	readCurrentFailureView(t, f, "/api/runs/counts?by_repo=true&latest=true&since="+since, &counts)
	if counts.Failed != 2 || counts.Passed != 1 || counts.Repositories == nil || len(*counts.Repositories) != 1 || (*counts.Repositories)[0].Counts[stepmodel.RunFailed] != 2 {
		t.Fatal(counts)
	}
	var plain apicontract.RunCounts
	readCurrentFailureView(t, f, "/api/runs/counts?latest=true", &plain)
	if plain.Failed != 2 || plain.Total == nil || *plain.Total != 3 {
		t.Fatal("latest-only count used history fast path", plain)
	}

}

func checkCurrentFailureRepository(t *testing.T, f *fixture) {
	page := listRepos(t, f, workerCaller(), true)
	if len(page.Repositories) != 1 || page.Repositories[0].LatestRun == nil || page.Repositories[0].LatestRun.ID != fmt.Sprintf("%032x", 4) || len(page.Repositories[0].RecentRuns) != 5 {
		t.Fatal(page)
	}
}

func checkCurrentFailureHistory(t *testing.T, f *fixture, since string) {
	var counts apicontract.RunCounts
	readCurrentFailureView(t, f, "/api/runs/counts?by_repo=true&since="+since, &counts)
	if counts.Total == nil || *counts.Total != 5 || counts.Failed != 4 {
		t.Fatal(counts)
	}
	var page apicontract.RunPage
	readCurrentFailureView(t, f, "/api/runs?view=all", &page)
	if len(page.Runs) != 5 {
		t.Fatal(page)
	}
}
