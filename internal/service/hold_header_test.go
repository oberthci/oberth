package service_test

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestHeldRunHeaderUsesListedSnapshot(t *testing.T) {
	f := heldFixture(t)
	calls := 0
	f.holds.Listing = func(context.Context, stateport.Run) ([]model.LiveHold, error) {
		calls++
		if calls > 1 {
			return nil, fmt.Errorf("hold snapshot read twice")
		}
		return []model.LiveHold{fixtureHold(runID)}, nil
	}
	page, err := f.s.RunList(t.Context(), caller(), viewQuery{Held: true})
	if err != nil || len(page.Runs) != 1 || calls != 1 {
		t.Fatal("held list did not reuse its snapshot", page, err, calls)
	}
	checkServerAssistanceHeader(t, page.Runs[0], model.AssistanceExclusion{Reason: model.AssistanceHeld, Step: "build"})
}

func TestHoldHeaderUsesBoundStepsBeforePagination(t *testing.T) {
	for _, offset := range []int{0, 1} {
		t.Run(fmt.Sprint(offset), func(t *testing.T) { checkHoldHeaderBoundSteps(t, offset) })
	}
}

func checkHoldHeaderBoundSteps(t *testing.T, offset int) {
	t.Helper()
	f := heldFixture(t)
	claimCurrentHold(t, f)
	steps, err := f.store.native.Steps(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	// The first raw attempt matches a hold, but has no Workflow provenance.
	steps[0].Diagnostic = nil
	sibling := fixtureHold(runID)
	sibling.Step, sibling.NodeID, sibling.PodName, sibling.PodUID = "test", "test-node", "test-pod", "test-uid"
	steps[1].Status = stepmodel.StepRunning
	steps[1].Diagnostic = &stepmodel.NativeDiagnostic{Source: "node", WorkflowUID: "workflow-uid"}
	steps[1].Attempts = []stepmodel.StepAttempt{{NodeID: sibling.NodeID, PodName: sibling.PodName, Status: stepmodel.StepRunning}}
	f.store.native.SeedSteps(runID, steps)
	f.holds.setLive(runID, []model.LiveHold{fixtureHold(runID), sibling})
	got, err := f.s.RunGet(t.Context(), caller(), viewQuery{ID: runID, Offset: offset, Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	if got.DisplayReason != "held for a fix" || len(got.Holds) != 1 || got.Holds[0].Step != "test" {
		t.Fatalf("header holds must match bound steps: reason=%q holds=%+v", got.DisplayReason, got.Holds)
	}
	checkServerAssistanceHeader(t, got, model.AssistanceExclusion{Reason: "held", Step: "test"})
	if got.AssistanceExclusion != (model.AssistanceExclusion{Reason: "held", Step: "build"}) {
		t.Fatal("header selection changed frozen evidence", got.AssistanceExclusion)
	}
	want := []stepmodel.StepStatus{stepmodel.StepRunning, stepmodel.StepHeld}[offset]
	if len(got.Steps) != 1 || got.Steps[0].Status != want {
		t.Fatal("unexpected bound step", got.Steps)
	}
}

func checkServerAssistanceHeader(t *testing.T, got apicontract.RunRecord, want model.AssistanceExclusion) {
	t.Helper()
	raw, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	var wire struct {
		Header model.AssistanceExclusion `json:"assistance_header"`
	}
	if err := json.Unmarshal(raw, &wire); err != nil || wire.Header != want {
		t.Fatalf("server must choose live header before paging: header=%+v err=%v", wire.Header, err)
	}
}

func TestTerminalAssistanceHeaderUsesStepNameBeforePagination(t *testing.T) {
	for _, offset := range []int{0, 1} {
		t.Run(fmt.Sprint(offset), func(t *testing.T) {
			f := setup(t)
			r := f.seed(stepmodel.RunFailed)
			r.Origin.HoldExcluded = true
			r.Origin.AssistanceExclusion = model.AssistanceExclusion{Reason: model.AssistanceHoldUnknown, Step: "[0].verify"}
			f.store.native.SeedRun(r)
			f.store.native.SeedSteps(r.ID, []stepmodel.RunStep{{Path: "[0].verify", Name: "verify", Status: stepmodel.StepFailed}, {Path: "[1].package", Name: "package", Status: stepmodel.StepSkipped}})
			got, err := f.s.RunGet(t.Context(), caller(), viewQuery{ID: r.ID, Offset: offset, Limit: 1})
			if err != nil {
				t.Fatal(err)
			}
			checkServerAssistanceHeader(t, got, model.AssistanceExclusion{Reason: model.AssistanceHoldUnknown, Step: "verify"})
			if got.AssistanceExclusion != r.Origin.AssistanceExclusion {
				t.Fatal("display changed frozen evidence", got.AssistanceExclusion)
			}
		})
	}
}

func TestTerminalAssistanceHeaderMissingStepDoesNotExposePath(t *testing.T) {
	f := setup(t)
	r := f.seed(stepmodel.RunFailed)
	r.Origin.HoldExcluded = true
	r.Origin.AssistanceExclusion = model.AssistanceExclusion{Reason: model.AssistanceHoldUnknown, Step: "[0].verify"}
	f.store.native.SeedRun(r)
	got, err := f.s.RunGet(t.Context(), caller(), viewQuery{ID: r.ID})
	if err != nil {
		t.Fatal(err)
	}
	checkServerAssistanceHeader(t, got, model.AssistanceExclusion{Reason: model.AssistanceHoldUnknown, Step: model.AssistanceUnknownStep})
	if got.AssistanceExclusion != r.Origin.AssistanceExclusion {
		t.Fatal("display changed frozen evidence", got.AssistanceExclusion)
	}
}

func TestRunningAssistanceHeaderUsesStepNameBeforePagination(t *testing.T) {
	f := setup(t)
	r := f.seed(stepmodel.RunRunning)
	r.Origin.HoldExcluded = true
	r.Origin.AssistanceExclusion = model.AssistanceExclusion{Reason: model.AssistanceHoldUnknown, Step: "[0].verify"}
	f.store.native.SeedRun(r)
	f.store.native.SeedSteps(r.ID, []stepmodel.RunStep{{Path: "[0].verify", Name: "verify", Status: stepmodel.StepRunning}, {Path: "[1].package", Name: "package", Status: stepmodel.StepRunning}})
	got, err := f.s.RunGet(t.Context(), caller(), viewQuery{ID: r.ID, Offset: 1, Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	if got.AssistanceExclusion != r.Origin.AssistanceExclusion {
		t.Fatal("display changed frozen evidence", got.AssistanceExclusion)
	}
	checkServerAssistanceHeader(t, got, model.AssistanceExclusion{Reason: model.AssistanceHoldUnknown, Step: "verify"})
}

func TestCancelledUnknownHoldHeaderKeepsPromotionExcluded(t *testing.T) {
	f, db, _, _ := realNoticeFixture(t)
	if err := f.s.Finished(t.Context(), service.FinishedRun{RunID: runID, Status: stepmodel.RunCancelled}); err != nil {
		t.Fatal(err)
	}
	before, err := db.Run(t.Context(), runID)
	if err != nil || before.Origin.AssistanceExclusion.Reason != model.AssistanceHoldUnknown || !before.Origin.HoldExcluded {
		t.Fatal("cancelled armed run lost its frozen exclusion", before, err)
	}
	got, err := f.s.RunGet(t.Context(), caller(), viewQuery{ID: runID})
	if err != nil {
		t.Fatal(err)
	}
	page, err := f.s.RunList(t.Context(), caller(), viewQuery{})
	if err != nil || len(page.Runs) != 1 {
		t.Fatal(page, err)
	}
	if got.AssistanceExclusion != before.Origin.AssistanceExclusion {
		t.Fatal("display changed evidence", got.AssistanceExclusion)
	}
	checkServerAssistanceHeader(t, got, model.AssistanceExclusion{})
	checkServerAssistanceHeader(t, page.Runs[0], model.AssistanceExclusion{})
	after, err := db.Run(t.Context(), runID)
	if err != nil || !reflect.DeepEqual(before, after) {
		t.Fatal("display changed stored run", after, err)
	}
	for _, actor := range []apicontract.Caller{{Actor: caller()}, {Actor: admin()}} {
		_, err := f.s.PreparePromote(t.Context(), actor, apicontract.PromoteArgs{Repo: repository, SHA: head})
		requireCode(t, err, publicerr.Forbidden)
	}
}

func TestCancelledKnownAssistanceHeaderStaysVisible(t *testing.T) {
	for _, reason := range []string{model.AssistanceResumed, model.AssistancePodReplaced} {
		f := setup(t)
		r := f.seed(stepmodel.RunCancelled)
		r.Origin.HoldExcluded = true
		r.Origin.AssistanceExclusion = model.AssistanceExclusion{Reason: reason, Step: "build"}
		f.store.native.SeedRun(r)
		got, err := f.s.RunGet(t.Context(), caller(), viewQuery{ID: r.ID})
		if err != nil {
			t.Fatal(err)
		}
		checkServerAssistanceHeader(t, got, r.Origin.AssistanceExclusion)
	}
}
