package app_test

import (
	"testing"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/app"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"github.com/oberthci/oberth/internal/workflowpolicy"
)

func TestReleaseBuildUsesAllTriggerHistoryInStore(t *testing.T) {
	for _, trigger := range []model.RunTrigger{model.TriggerPromotion, model.TriggerSchedule, model.TriggerTag} {
		for _, result := range []string{"only pass", "failed", "running", "assisted"} {
			t.Run(string(trigger)+"/"+result, func(t *testing.T) {
				checkReleaseTriggerHistory(t, trigger, result)
			})
		}
	}
}

func checkReleaseTriggerHistory(t *testing.T, trigger model.RunTrigger, result string) {
	t.Helper()
	f := newFixture(t)
	if result != "only pass" {
		f.saveReleaseBuild(t, "older", model.TriggerBranch, "passed")
	}
	f.saveReleaseBuild(t, "newer", trigger, result)
	r := releaseRequest()
	facts, err := app.VerifiedReleaseFacts(t.Context(), r, workflowpolicy.ReleaseFile, f.runs.Store)
	if result == "only pass" {
		if err != nil || facts.BuildStatus != "passed" {
			t.Fatal("non-branch build pass did not qualify", facts, err)
		}
	} else {
		expectRefusal(t, err, "release_build")
	}
	// Promotion continues to select only its source branch history.
	rows, err := service.LatestBuild(t.Context(), f.runs.Store, r.Repository, r.Ref.CommitSHA)
	if err != nil || result == "only pass" && len(rows) != 0 || result != "only pass" && (len(rows) != 1 || rows[0].ID != "older") {
		t.Fatal("release trigger scope leaked into promotion", rows, err)
	}
}

func (f *fixture) saveReleaseBuild(t *testing.T, id string, trigger model.RunTrigger, result string) {
	t.Helper()
	v := mustAdmit(t, f.new(t), f).View()
	v.RunID, v.Trigger = id, trigger
	p, err := admissioncontract.Seal(v)
	if err != nil {
		t.Fatal("seal", err)
	}
	b := batch(p, id)
	b.Runs[0].Request.Assist = new(true)
	if _, err = f.runs.AcceptBatch(t.Context(), b); err != nil {
		t.Fatal("accept", err)
	}
	if err = f.runs.BindWorkflow(t.Context(), stateport.Action{Actor: request().Actor.Identity}, binding(p.View())); err != nil {
		t.Fatal("bind", err)
	}
	if err = f.runs.SaveProgress(t.Context(), id, stateport.Progress{Steps: []stepmodel.RunStep{{Path: v.Plan.Entries[0].Path, Status: stepmodel.StepRunning, AttemptCount: 1, Attempts: []stepmodel.StepAttempt{{NodeID: "build", Status: stepmodel.StepRunning}}}}}); err != nil {
		t.Fatal("progress", err)
	}
	if result == "running" {
		return
	}
	r, err := f.runs.Run(t.Context(), id)
	if err != nil {
		t.Fatal("read", err)
	}
	if result == "assisted" {
		r = f.assistReleaseBuild(t, r, v.Plan.Entries[0].Path)
	}
	status := stepmodel.RunPassed
	if result == "failed" {
		status = stepmodel.RunFailed
	}
	if err = f.runs.Finish(t.Context(), stateport.Action{}, stateport.RunUpdate{ID: id, Revision: r.Revision, Status: status}); err != nil {
		t.Fatal("finish", err)
	}
}

func (f *fixture) assistReleaseBuild(t *testing.T, r stateport.Run, path string) stateport.Run {
	t.Helper()
	q := stateport.HoldAction{RunID: r.ID, Revision: r.Revision, Step: path, NodeID: "build", PodUID: "pod", Kind: "cycle", Argv: []string{"diagnose"}, TimeoutS: 60, Cycle: &stateport.AssistCycleChange{Operation: "exec", NativeUID: r.Origin.NativeUID(), Generation: 1}}
	if err := f.runs.Assist(t.Context(), stateport.Action{Actor: request().Actor.Identity}, q); err != nil {
		t.Fatal("assist", err)
	}
	r, err := f.runs.Run(t.Context(), r.ID)
	if err != nil || !r.Origin.Assisted {
		t.Fatal("fixture did not persist assistance", r.Origin, err)
	}
	return r
}

func TestReleaseBuildExcludesReleaseAndResumedAcrossTriggers(t *testing.T) {
	for _, kind := range []string{"release", "resumed"} {
		for _, older := range []bool{false, true} {
			t.Run(kind+"/"+map[bool]string{false: "alone", true: "over pass"}[older], func(t *testing.T) {
				checkExcludedReleaseHistory(t, kind, older)
			})
		}
	}
}

func checkExcludedReleaseHistory(t *testing.T, kind string, older bool) {
	t.Helper()
	r, h := releaseRequest(), buildHistory()
	other := h[0].Clone()
	other.ID, other.Sequence, other.Status = "excluded", 2, stepmodel.RunFailed
	other.Origin.Trigger = model.TriggerPromotion
	if kind == "release" {
		other.Release = true
	} else {
		other.Origin.ResumedFrom = "original"
	}
	if !older {
		h = nil
	}
	h = append(releaseHistory{other}, h...)
	facts, err := app.VerifiedReleaseFacts(t.Context(), r, workflowpolicy.ReleaseFile, h)
	if older {
		if err != nil || facts.BuildStatus != "passed" {
			t.Fatal(facts, err)
		}
	} else {
		expectRefusal(t, err, "release_build")
	}
}
