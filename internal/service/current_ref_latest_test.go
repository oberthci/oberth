package service_test

import (
	"fmt"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestLatestListAndCountsAgreeForEveryStatus(t *testing.T) {
	f := setup(t)
	seed := f.seed(stepmodel.RunFailed)
	for i, status := range []stepmodel.RunStatus{stepmodel.RunPassed, stepmodel.RunFailed, stepmodel.RunQueued, stepmodel.RunRunning, stepmodel.RunCancelled} {
		r := seed
		r.ID = fmt.Sprintf("%032x", i+1)
		r.Ref = fmt.Sprintf("refs/heads/status-%d", i)
		r.Status = status
		f.store.native.SeedRun(r)
		r.ID = fmt.Sprintf("%032x", i+101)
		r.Status = stepmodel.RunPassed
		f.store.native.SeedRun(r)
	}
	var counts apicontract.RunCounts
	readCurrentFailureView(t, f, "/api/runs/counts?latest=true", &counts)
	for status, want := range map[string]int{"": 6, "passed": 5, "failed": 1, "queued": 0, "running": 0, "cancelled": 0} {
		var page apicontract.RunPage
		readCurrentFailureView(t, f, "/api/runs?latest=true&status="+status, &page)
		if len(page.Runs) != want {
			t.Fatal("latest list resurrected matching history", status, page)
		}
	}
	if counts.Total == nil || *counts.Total != 6 || counts.Passed != 5 || counts.Failed != 1 || counts.Running != 0 || counts.Cancelled != 0 || counts.Queued != 0 {
		t.Fatal(counts)
	}
}

func TestDeletedOnlyRepositoryKeepsHistoryWithoutCurrentRun(t *testing.T) {
	f := setup(t)
	run := f.seed(stepmodel.RunFailed)
	req := model.CIRequest{ReceiveID: "delete-only", Repo: repository, Ref: run.Ref, PreviousSHA: head, Actor: caller(), Trigger: model.TriggerBranch}
	_, err := f.store.native.AcceptBatch(t.Context(), stateport.BatchAcceptance{ReceiveID: req.ReceiveID, Repository: repository, Actor: req.Actor, Deletions: []stateport.BranchDeletion{{Request: req, Publication: model.Publication{ID: req.ReceiveID, Repo: repository, Ref: req.Ref, Actor: req.Actor.Identity, PreviousSHA: new(head)}}}})
	if err != nil {
		t.Fatal(err)
	}
	page := listRepos(t, f, workerCaller(), true)
	if len(page.Repositories) != 1 || page.Repositories[0].LatestRun != nil || len(page.Repositories[0].RecentRuns) != 1 {
		t.Fatal(page)
	}
}
