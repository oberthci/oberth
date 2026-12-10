package contracttest

import (
	"testing"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func checkCurrentRefs(t *testing.T, f RunFixture) {
	old := acceptOneRun(t, f, RunCase{ID: "old-failure", Ref: "refs/heads/replaced"})
	live := acceptOneRun(t, f, RunCase{ID: "live-failure", Ref: "refs/heads/live"})
	_ = acceptOneRun(t, f, RunCase{ID: "replacement", Ref: old.Ref})
	deleted := acceptOneRun(t, f, RunCase{ID: "dead-failure", Ref: "refs/heads/deleted"})
	tag := acceptOneRun(t, f, RunCase{ID: "tag-failure", Ref: "refs/tags/v1", Trigger: model.TriggerTag})
	for _, r := range []stateport.Run{old, live, deleted, tag} {
		mustRun(t, f.Port.Finish(t.Context(), stateport.Action{Actor: "operator"}, stateport.RunUpdate{ID: r.ID, Revision: r.Revision, Status: stepmodel.RunFailed}))
	}
	req := batchFor(t, f, RunCase{ID: "delete-request", Ref: deleted.Ref}).Runs[0].Request
	req.ObjectSHA, req.CommitSHA, req.PreviousSHA = "", nil, deleted.ObjectSHA
	deletion := stateport.BatchAcceptance{ReceiveID: req.ReceiveID, Repository: req.Repo, Actor: req.Actor, Deletions: []stateport.BranchDeletion{{Request: req, Publication: model.Publication{ID: "delete", Repo: req.Repo, Ref: req.Ref, Actor: req.Actor.Identity, PreviousSHA: new(req.PreviousSHA)}}}}
	_, err := f.Port.AcceptBatch(t.Context(), deletion)
	mustRun(t, err)
	q := stateport.RunFilter{CurrentRefs: true, Status: stepmodel.RunFailed, Limit: 1, Repositories: []string{live.Repo}, Since: live.CreatedAt}
	rows, err := f.Port.Runs(t.Context(), q)
	mustRun(t, err)
	if len(rows) != 1 || rows[0].ID != tag.ID {
		t.Fatal("current failures lost release tag or included old runs", rows)
	}
	groups, err := f.Port.RunCountGroups(t.Context(), q)
	mustRun(t, err)
	if len(groups) != 1 || groups[0].Count != 2 {
		t.Fatal("current counts differ from view", groups)
	}
	checkCurrentRefCursor(t, f, q)
	q.Status = ""
	q.LatestRepository = true
	rows, err = f.Port.Runs(t.Context(), q)
	mustRun(t, err)
	if len(rows) != 1 || rows[0].ID != tag.ID {
		t.Fatal("repository latest lost release tag", rows)
	}
	checkCurrentBranchRecreation(t, f, deletion, deleted)
}

func checkCurrentBranchRecreation(t *testing.T, f RunFixture, deletion stateport.BatchAcceptance, deleted stateport.Run) {
	req := deletion.Deletions[0].Request
	req.ReceiveID, req.ObjectSHA, req.CommitSHA, req.PreviousSHA = "recreated", deleted.ObjectSHA, deleted.CommitSHA, ""
	_, err := f.Port.AcceptBatch(t.Context(), stateport.BatchAcceptance{ReceiveID: req.ReceiveID, Repository: req.Repo, Actor: req.Actor, Received: []model.CIRequest{req}})
	mustRun(t, err)
	_, err = f.Port.AcceptBatch(t.Context(), deletion)
	mustRun(t, err)
	q := stateport.RunFilter{CurrentRefs: true, Status: stepmodel.RunFailed, Repositories: []string{deleted.Repo}, Limit: 100}
	rows, err := f.Port.Runs(t.Context(), q)
	mustRun(t, err)
	if len(rows) != 3 {
		t.Fatal("receipt-only recreation or replay changed branch liveness", rows)
	}

	deletion.ReceiveID = "delete-again"
	deletion.Deletions[0].Request.ReceiveID = deletion.ReceiveID
	deletion.Deletions[0].Publication.ID = "delete-again"
	_, err = f.Port.AcceptBatch(t.Context(), deletion)
	mustRun(t, err)
	rows, err = f.Port.Runs(t.Context(), q)
	mustRun(t, err)
	if len(rows) != 2 {
		t.Fatal("second deletion did not hide recreated branch", rows)
	}
	groups, err := f.Port.RunCountGroups(t.Context(), q)
	mustRun(t, err)
	if len(groups) != 1 || groups[0].Count != 2 {
		t.Fatal("second deletion did not update counts", groups)
	}
	q.CurrentRefs = false
	q.Status = ""
	rows, err = f.Port.Runs(t.Context(), q)
	mustRun(t, err)
	if len(rows) != 5 {
		t.Fatal("history changed", rows)
	}
}

func checkCurrentRefCursor(t *testing.T, f RunFixture, q stateport.RunFilter) {
	rows, err := f.Port.Runs(t.Context(), q)
	mustRun(t, err)
	q.Cursor = rows[0].ID
	rows, err = f.Port.Runs(t.Context(), q)
	mustRun(t, err)
	if len(rows) != 1 || rows[0].Ref != "refs/heads/live" {
		t.Fatal("cursor lost current failure", rows)
	}
	q.Cursor = rows[0].ID
	rows, err = f.Port.Runs(t.Context(), q)
	mustRun(t, err)
	if len(rows) != 0 {
		t.Fatal("cursor resurrected old failure", rows)
	}
}
