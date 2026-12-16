package service_test

import (
	"reflect"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestUnarmedReasonsOnRunGetHoldListAndWait(t *testing.T) {
	for _, status := range []stepmodel.RunStatus{stepmodel.RunRunning, stepmodel.RunFailed} {
		t.Run(string(status), func(t *testing.T) { checkUnarmedSurfaces(t, status) })
	}
}

func checkUnarmedSurfaces(t *testing.T, status stepmodel.RunStatus) {
	t.Helper()
	f := heldFixture(t)
	r, err := f.store.Run(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	r.Status = status
	r.Admission.Plan.Entries = []admissioncontract.PlanEntry{
		{Path: "build", Name: "build", HoldEligible: true, HoldArmed: true},
		{Path: "plan", Name: "plan", HoldRefusal: "reads a secret"},
		{Path: "tfplan-test", Name: "tfplan-test", HoldRefusal: "retries on failure"},
		{Path: "other", Name: "other", HoldEligible: true},
	}
	if status == stepmodel.RunFailed {
		r.FinishedAt = new(at())
		f.holds.setLive(runID, nil)
	}
	f.store.native.SeedRun(r)
	want := []model.UnarmedStep{{Step: "plan", Name: "plan", Reason: "not armed: reads a secret"}, {Step: "tfplan-test", Name: "tfplan-test", Reason: "not armed: retries on failure"}, {Step: "other", Name: "other", Reason: "not armed: reason unavailable"}}
	run, err := f.s.RunGet(t.Context(), workerCaller().Actor, viewQuery{ID: runID})
	if err != nil || !reflect.DeepEqual(run.UnarmedSteps, want) {
		t.Fatal(run.UnarmedSteps, err)
	}
	checkUnarmedHoldPage(t, f, status, want)
	wait, err := f.s.RunWait(t.Context(), workerCaller().Actor, viewQuery{ID: runID, Until: "held"}, time.Second)
	if err != nil || !reflect.DeepEqual(wait.UnarmedSteps, want) {
		t.Fatal(wait, err)
	}
	checkUnarmedCannotExecute(t, f)
}

func TestUnrequestedRunHasNoUnarmedNotices(t *testing.T) {
	f := heldFixture(t)
	r, err := f.store.Run(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	r.Origin.AssistRequested = false
	r.Admission.Plan.Entries[0].HoldArmed = false
	r.Admission.Plan.Entries[0].HoldRefusal = "reads a secret"
	f.store.native.SeedRun(r)
	run, err := f.s.RunGet(t.Context(), workerCaller().Actor, viewQuery{ID: runID})
	if err != nil || len(run.UnarmedSteps) != 0 {
		t.Fatal(run, err)
	}
}

func TestUnarmedTaskReasonsSurviveDrain(t *testing.T) {
	f := setup(t)
	db := landedStore(t, f)
	landedRepository(t, db)
	b := batch(t)
	b.Runs[0].Request.Assist = new(true)
	view := landedAdmission(t, runID, b.Runs[0].Request).View()
	view.Plan.Entries[0].HoldArmed = false
	view.Plan.Entries[0].HoldEligible = false
	view.Plan.Entries[0].HoldRefusal = "retries on failure"
	prepared, err := admissioncontract.Seal(view)
	if err != nil {
		t.Fatal(err)
	}
	b.Runs[0].Prepared = prepared
	if _, err = db.AcceptBatch(t.Context(), b); err != nil {
		t.Fatal(err)
	}
	useNoticeStore(t, f, db)
	if err = f.s.Finished(t.Context(), service.FinishedRun{RunID: runID, Status: stepmodel.RunFailed, Reason: "step failed"}); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		task := createObservation(t, f, "run_wait", apicontract.RunWaitArgs{ID: runID, Until: "held"})
		out := observationPayload[apicontract.WaitResult](t, readObservation(t, f, task.TaskID))
		if !out.HoldsDrained || len(out.HeldNotices) != 0 || len(out.UnarmedSteps) != 1 || out.UnarmedSteps[0].Reason != "not armed: retries on failure" {
			t.Fatal(out)
		}
		f.restart(t)
	}
}

func checkUnarmedHoldPage(t *testing.T, f *fixture, status stepmodel.RunStatus, want []model.UnarmedStep) {
	t.Helper()
	list, err := f.s.PrepareRunHoldList(t.Context(), workerCaller(), apicontract.RunHoldListArgs{ID: runID})
	if err != nil {
		t.Fatal(err)
	}
	page, err := list(t.Context())
	live := 0
	if status == stepmodel.RunRunning {
		live = 1
	}
	if err != nil || len(page.Holds) != live+len(want) {
		t.Fatal(page, err)
	}
	for i, h := range page.Holds[live:] {
		if h.Step != want[i].Step || h.Reason != want[i].Reason {
			t.Fatal(h)
		}
		if h.HeldNotice != (model.HeldNotice{RunID: runID, Step: want[i].Step, Reason: want[i].Reason}) || h.Actionable || h.AvailabilityUnknown {
			t.Fatal(h)
		}
	}
}

func checkUnarmedCannotExecute(t *testing.T, f *fixture) {
	t.Helper()

	// The public diagnostic row is never selectable as hold authority.
	call, err := f.s.PrepareRunHoldExec(t.Context(), workerCaller(), apicontract.RunHoldExecArgs{ID: runID, Step: "tfplan-test", Argv: []string{"true"}, Reason: "inspect step"})
	if err == nil {
		_, err = call(t.Context())
	}
	if err == nil {
		t.Fatal("unarmed diagnostic became a live hold")
	}
}
