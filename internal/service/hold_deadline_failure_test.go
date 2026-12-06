package service_test

import (
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"github.com/oberthci/oberth/internal/store"
)

func TestHoldListDeadlineFailureRealStore(t *testing.T) {
	f, db, _, _ := realNoticeFixture(t)
	r, err := db.Run(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	bindDeadlineRun(t, db, r)
	call, err := f.s.PrepareRunHoldList(t.Context(), workerCaller(), apicontract.RunHoldListArgs{ID: runID})
	if err != nil {
		t.Fatal(err)
	}
	step := stepmodel.RunStep{Path: "build", Status: stepmodel.StepFailed, DisplayReason: "step timed out", FailureClass: stepmodel.FailureDeadline}
	if err = db.SaveProgress(t.Context(), r.ID, stateport.Progress{Steps: []stepmodel.RunStep{step}}); err != nil {
		t.Fatal(err)
	}
	before, err := db.Run(t.Context(), r.ID)
	if err != nil || before.Status != stepmodel.RunRunning || before.Assistance.Count != 0 {
		t.Fatal("fixture must be running with no intervention", before, err)
	}
	page, err := call(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	assertDeadlineHoldPage(t, page)
	assertDeadlineListStats(t, db, r)
	after, err := db.Run(t.Context(), r.ID)
	if err != nil || !reflect.DeepEqual(before, after) {
		t.Fatal("diagnostic hold listing changed the run", after, err)
	}
}

func assertDeadlineHoldPage(t *testing.T, page apicontract.HoldPage) {
	t.Helper()
	raw, err := json.Marshal(page)
	if err != nil {
		t.Fatal(err)
	}
	var fresh apicontract.HoldPage
	if err = json.Unmarshal(raw, &fresh); err != nil {
		t.Fatal(err)
	}
	want := model.LiveHold{HeldNotice: model.HeldNotice{RunID: runID, Step: "build"}, Reason: "step timed out"}
	if !reflect.DeepEqual(fresh.Holds, []model.LiveHold{want}) {
		t.Fatal("deadline reason missing or became hold authority", string(raw))
	}
}

func assertDeadlineListStats(t *testing.T, db *store.Store, r stateport.Run) {
	t.Helper()
	stats, err := db.AssistStats(t.Context(), stateport.AssistStatsFilter{Since: r.CreatedAt.Add(-time.Hour), Until: r.CreatedAt.Add(time.Hour), Repositories: []string{r.Repo}})
	if err != nil || stats.Totals.HoldsNotOffered != 1 || !reflect.DeepEqual(stats.Totals.NotOfferedReasons, []model.AssistReasonCount{{Reason: "step timed out", Count: 1}}) {
		t.Fatal("hold list and stats disagree", stats, err)
	}
}

func bindDeadlineRun(t *testing.T, db *store.Store, r stateport.Run) {
	t.Helper()
	binding := nativebinding.RunBinding{RunID: r.ID, RepositoryID: r.RepositoryID, Revision: sourcecontract.Revision{Repository: r.Repo, Commit: *r.CommitSHA}, Ref: r.Ref, Trigger: string(r.Origin.Trigger), Identity: r.Admission.Digest, SpecSHA256: r.Admission.SpecDigest, Workflow: nativebinding.Object{Namespace: "runs", Name: "workflow", UID: "uid"}}
	if err := db.BindWorkflow(t.Context(), stateport.Action{Actor: caller().Identity}, binding); err != nil {
		t.Fatal(err)
	}
}
