package service_test

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func nextSnapshot(r *stateport.Run) {
	r.Origin.WorkflowUID = "workflow-uid"
	r.Admission.SourceBindings = []sourcecontract.Binding{{Descriptor: sourcecontract.Descriptor{Kind: sourcecontract.Main}, Export: sourcecontract.Export{DefaultBranch: sourcecontract.Ref{Name: "refs/heads/main"}}}}
}

func TestRunNextAdviceAcrossReads(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status stepmodel.RunStatus
		change func(*stateport.Run)
		want   string
	}{
		{"queued", stepmodel.RunQueued, nil, "oberth run wait " + runID},
		{"running", stepmodel.RunRunning, nil, "oberth run wait " + runID},
		{"cancelled", stepmodel.RunCancelled, nil, "oberth log " + runID},
		{"infrastructure", stepmodel.RunFailed, func(r *stateport.Run) { r.Failure = &stepmodel.FailureRecord{Class: stepmodel.FailureInfrastructure} }, "oberth run rerun " + runID},
		{"author", stepmodel.RunFailed, func(r *stateport.Run) { r.Failure = &stepmodel.FailureRecord{Class: stepmodel.FailureAuthor} }, "git push oberth HEAD # run_resume " + runID + "; ~1/2 steps"},
		{"pipeline changed", stepmodel.RunFailed, func(r *stateport.Run) {
			r.DisplayReason = "pipeline changed; push for a full run"
			r.Failure = &stepmodel.FailureRecord{Class: stepmodel.FailureAuthor}
		}, "git push oberth HEAD -o oberth.run=1"},
		{"unknown", stepmodel.RunFailed, nil, "oberth log " + runID},
		{"passed branch", stepmodel.RunPassed, nil, "oberth promote " + head},
		{"passed optional file", stepmodel.RunPassed, func(r *stateport.Run) { r.Origin.RequestedFile = ".oberth/demo.yaml" }, "oberth log " + runID},
		{"passed explicit build", stepmodel.RunPassed, func(r *stateport.Run) { r.Origin.RequestedFile = ".oberth/build.yaml" }, "oberth promote " + head},
		{"passed default", stepmodel.RunPassed, func(r *stateport.Run) { r.Ref = "refs/heads/main" }, "oberth log " + runID},
		{"passed schedule", stepmodel.RunPassed, func(r *stateport.Run) { r.Origin.Trigger = model.TriggerSchedule; r.Origin.ScheduleEntry = "nightly" }, "oberth log " + runID},
		{"passed tag", stepmodel.RunPassed, func(r *stateport.Run) { r.Origin.Trigger = model.TriggerTag }, "oberth log " + runID},
		{"assisted pass without saved patch", stepmodel.RunPassed, func(r *stateport.Run) { r.Origin.Assisted = true }, "oberth log " + runID},
		{"excluded pass", stepmodel.RunPassed, func(r *stateport.Run) { r.Origin.HoldExcluded = true }, "oberth log " + runID},
		{"resumed pass", stepmodel.RunPassed, func(r *stateport.Run) { r.Origin.ResumedFrom = resumedID }, "oberth run rerun " + runID},
		{"assist unused", stepmodel.RunPassed, func(r *stateport.Run) { r.Origin.AssistRequested = true }, "oberth promote " + head},
		{"default failure", stepmodel.RunFailed, func(r *stateport.Run) {
			r.Ref = "refs/heads/main"
			r.Failure = &stepmodel.FailureRecord{Class: stepmodel.FailureAuthor}
		}, "oberth log " + runID},
		{"no binding", stepmodel.RunFailed, func(r *stateport.Run) {
			r.Origin.WorkflowUID = ""
			r.Failure = &stepmodel.FailureRecord{Class: stepmodel.FailureAuthor}
		}, "git push oberth HEAD -o oberth.run=1"},
		{"unknown default", stepmodel.RunPassed, func(r *stateport.Run) { r.Admission.SourceBindings = nil }, "oberth log " + runID},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := setup(t)
			r := f.seed(tc.status)
			nextSnapshot(&r)
			if tc.change != nil {
				tc.change(&r)
			}
			f.store.native.SeedRun(r)
			f.store.native.SeedSteps(r.ID, []stepmodel.RunStep{{Path: "build", Name: "build", Status: stepmodel.StepPassed}, {Path: "test", Name: "test", Status: stepmodel.StepFailed}})
			before := f.store.Calls()
			for _, v := range readNextViews(t, f, r) {
				want := tc.want
				if tc.name == "author" || tc.name == "unknown" {
					want = "git push oberth HEAD -o oberth.run=1"
				}
				requireNextAdvice(t, v, want)
			}
			after := f.store.Calls()
			for _, key := range []string{"Assist", "Accept", "Mutate", "Audit"} {
				if before[key] != after[key] {
					t.Fatalf("advice wrote %s", key)
				}
			}
		})
	}
}

func readNextViews(t *testing.T, f *fixture, r stateport.Run) []stepmodel.RunSummary {
	t.Helper()
	return readNextViewsAs(t, f, r, caller())
}

func readNextViewsAs(t *testing.T, f *fixture, r stateport.Run, a actor.Actor) []stepmodel.RunSummary {
	t.Helper()
	got, err := f.s.RunGet(t.Context(), a, viewQuery{ID: r.ID, Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	page, err := f.s.RunList(t.Context(), a, viewQuery{Repo: repository})
	if err != nil || len(page.Runs) != 1 {
		t.Fatal(page, err)
	}
	if !r.Origin.Resumed() {
		requireCommitNext(t, f, a, got)
	}
	requireNextListAdvice(t, r, page.Runs[0].RunSummary, got.RunSummary)
	values := []stepmodel.RunSummary{got.RunSummary}
	if r.Status != stepmodel.RunRunning && r.Status != stepmodel.RunQueued {
		call, err := f.s.Service.PrepareWait(t.Context(), apicontract.Caller{Actor: a}, apicontract.WaitArgs{ID: r.ID})
		out, err := execute(t.Context(), call, err)
		if err != nil || out.Run == nil {
			t.Fatal("wait", err)
		}
		values = append(values, *out.Run)
	}
	for _, v := range values {
		if v.Status != r.Status {
			t.Fatal("advice changed verdict", v)
		}
	}
	return values
}

func requireCommitNext(t *testing.T, f *fixture, a actor.Actor, got apicontract.RunRecord) {
	t.Helper()
	call, err := f.s.PrepareStatus(t.Context(), apicontract.Caller{Actor: a}, apicontract.StatusArgs{Repo: got.Repo, Ref: *got.CommitSHA})
	status, err := execute(t.Context(), call, err)
	if err != nil || status.ID != got.ID || !reflect.DeepEqual(status.Next, got.Next) {
		t.Fatalf("commit status next=%+v, run get next=%+v: %v", status.Next, got.Next, err)
	}
}

func TestOptionalWorkflowNeedsDefaultBuildForPromotion(t *testing.T) {
	f := setup(t)
	r := f.seed(stepmodel.RunPassed)
	nextSnapshot(&r)
	r.Origin.RequestedFile = ".oberth/demo.yaml"
	f.store.native.SeedRun(r)
	c := apicontract.Caller{Actor: caller()}
	call, err := f.s.Service.PrepareWait(t.Context(), c, apicontract.WaitArgs{Repo: repository, SHA: head})
	result, err := execute(t.Context(), call, err)
	if err != nil || result.Run == nil {
		t.Fatal("commit wait", err)
	}
	requireNextAdvice(t, *result.Run, "oberth log "+runID)
	_, err = f.s.PreparePromote(t.Context(), c, apicontract.PromoteArgs{Repo: repository, SHA: head})
	if err == nil || !strings.Contains(err.Error(), ".oberth/build.yaml") {
		t.Fatalf("promotion refusal must name the required file: %v", err)
	}
}

func requireNextAdvice(t *testing.T, v stepmodel.RunSummary, want string) {
	t.Helper()
	if nextTestText(v.Next) != want || len([]rune(nextTestText(v.Next))) > 80 || strings.ContainsAny(nextTestText(v.Next), "\r\n") {
		t.Fatalf("next=%q, want %q", nextTestText(v.Next), want)
	}
}

func TestRunNextHeldUsesBoundSnapshotAndCompleteStepSet(t *testing.T) {
	for _, change := range []string{"live", "opened", "unknown", "released", "old node", "long step", "newline", "flag", "quoted", "paused"} {
		t.Run(change, func(t *testing.T) {
			f := heldFixture(t)
			h := fixtureHold(runID)
			h.RemainingMS = 240000 // An unopened notice window; an open grants OpenedMS.
			steps, err := f.store.native.Steps(t.Context(), runID)
			if err != nil {
				t.Fatal(err)
			}
			want := changeNextHold(&h, steps, change)
			f.store.native.SeedSteps(runID, steps)
			f.holds.setLive(runID, []model.LiveHold{h})
			got, err := f.s.RunGet(t.Context(), caller(), viewQuery{ID: runID, Offset: 1, Limit: 1})
			if err != nil || nextTestText(got.Next) != want {
				t.Fatalf("next=%q want %q: %v", nextTestText(got.Next), want, err)
			}
		})
	}
}

func TestRunListFailureNameFromAdmission(t *testing.T) {
	f := setup(t)
	r := f.seed(stepmodel.RunFailed)
	r.Admission.Plan.Entries[1].Name = "unit tests"
	r.Failure = &stepmodel.FailureRecord{Class: stepmodel.FailureAuthor, Step: "test", Name: "untrusted native name"}
	f.store.native.SeedRun(r)
	page, err := f.s.RunList(t.Context(), caller(), viewQuery{Repo: repository})
	if err != nil || len(page.Runs) != 1 {
		t.Fatal(page, err)
	}
	body, err := json.Marshal(page)
	if err != nil || !strings.Contains(string(body), `"failed_step_name":"unit tests"`) || strings.Contains(string(body), "untrusted native") {
		t.Fatal(string(body), err)
	}
}

func TestRunNextBoundsNativeChildAndLongHexIDs(t *testing.T) {
	for _, id := range []string{"oberth-cron-1y2p0ij32e8e7-" + strings.Repeat("a", 24) + "-9223372036854775807", strings.Repeat("a", 120)} {
		for _, status := range []stepmodel.RunStatus{stepmodel.RunRunning, stepmodel.RunFailed, stepmodel.RunPassed} {
			t.Run(id+string(status), func(t *testing.T) {
				f := setup(t)
				r := f.seed(status)
				r.ID = id
				r.Origin.Trigger = model.TriggerSchedule
				r.Failure = &stepmodel.FailureRecord{Class: stepmodel.FailureInfrastructure}
				f.store.native.SeedRun(r)
				got, err := f.s.RunGet(t.Context(), caller(), viewQuery{ID: id})
				if err != nil || nextTestText(got.Next) == "" || len([]rune(nextTestText(got.Next))) > 80 {
					t.Fatalf("next=%q: %v", nextTestText(got.Next), err)
				}
			})
		}
	}
}

func TestRunNextRepositorySummary(t *testing.T) {
	f := heldFixture(t)
	repoDefaultTopic(f)
	call, err := f.s.PrepareRepoList(t.Context(), workerCaller(), apicontract.RepoListArgs{})
	out, err := execute(t.Context(), call, err)
	if err != nil || len(out.Repositories) != 1 || out.Repositories[0].LatestRun == nil {
		t.Fatal(out, err)
	}
	requireNextAdvice(t, *out.Repositories[0].LatestRun, "oberth log "+runID+" "+fixtureHold(runID).Step+" # 20m left")
}

func changeNextHold(h *model.LiveHold, steps []stepmodel.RunStep, change string) string {
	want := "oberth log " + runID + " " + h.Step + " # 4m left to pick up"
	switch change {
	case "opened":
		h.OpenedMS = h.RemainingMS
		want = "oberth log " + runID + " " + h.Step + " # 4m left"
	case "unknown":
		h.AvailabilityUnknown = true
		want = "oberth run wait " + runID
	case "released":
		h.State = "released"
		h.Actionable = false
		want = "oberth run wait " + runID
	case "old node":
		h.NodeID = "stale"
		want = "oberth run wait " + runID
	case "long step":
		h.Step = strings.Repeat("x", 90)
		steps[0].Path = h.Step
		want = "oberth log " + runID
	case "newline":
		h.Step = "bad\nstep"
		steps[0].Path = h.Step
		want = "oberth log " + runID
	case "flag":
		h.Step = "--help"
		steps[0].Path = h.Step
		want = "oberth log " + runID
	case "quoted":
		h.Step = "[1].vet"
		steps[0].Path = h.Step
		want = "oberth log " + runID + " '[1].vet' # 4m left to pick up"
	case "paused":
		h.TTLPaused = true
		want = "oberth log " + runID + " " + h.Step
	}
	return want
}

func TestRunNextResumeUsesFlagIndependentManualRoute(t *testing.T) {
	f := setup(t)
	r := f.seed(stepmodel.RunFailed)
	old := strings.Repeat("b", 40)
	r.CommitSHA = &old
	r.ObjectSHA = old
	r.Failure = &stepmodel.FailureRecord{Class: stepmodel.FailureAuthor}
	nextSnapshot(&r)
	f.store.native.SeedRun(r)
	f.c.Git = resumeGit{f.c.Git, true}
	spy := &resumeStarterSpy{Starter: f.c.Starter}
	f.c.Starter = spy
	f.restart(t)
	wait, err := f.s.Service.PrepareWait(t.Context(), apicontract.Caller{Actor: caller()}, apicontract.WaitArgs{ID: r.ID})
	got, err := execute(t.Context(), wait, err)
	if err != nil || got.Run == nil {
		t.Fatal("terminal wait", err)
	}
	requireNextAdvice(t, *got.Run, "oberth log "+r.ID)
	if spy.calls != 0 {
		t.Fatal("advice started a retry")
	}
	// The ordinary parked push has moved the branch to head; the existing
	// explicit terminal endpoint validates that full fix commit independently.
	call, err := f.s.PrepareRunResume(t.Context(), workerCaller(), apicontract.RunResumeArgs{ID: r.ID, Commit: head})
	out, err := execute(t.Context(), call, err)
	if err != nil || out.Mode != "retry" || spy.calls != 1 {
		t.Fatal("manual terminal route failed", out, err, spy.calls)
	}
}

func requireNextListAdvice(t *testing.T, r stateport.Run, listed, single stepmodel.RunSummary) {
	t.Helper()
	wantList := "oberth log " + r.ID
	if r.Status == stepmodel.RunRunning || r.Status == stepmodel.RunQueued {
		wantList = nextTestText(single.Next)
	} else if !r.HasAdmission && r.Origin.NativeUID() == "" {
		wantList = "oberth run get " + r.ID + " --detail"
	}
	requireNextAdvice(t, listed, wantList)
}
