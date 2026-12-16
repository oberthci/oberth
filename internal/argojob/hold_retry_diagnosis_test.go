package argojob

import (
	"testing"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/stateport"
	statefake "github.com/oberthci/oberth/internal/stateport/fake"
	"github.com/oberthci/oberth/internal/stepmodel"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestReviewWarmRetryHoldFactDoesNotFreezeOOM(t *testing.T) {
	observer, tr, retry, p := warmRetryAfterEndedHold(t)
	first, err := observer.project(t.Context(), tr, retry, []*core.Pod{p})
	if err != nil {
		t.Fatal(err)
	}
	got := reviewBuildStep(t, first)
	if got.AttemptCount != 2 || got.DisplayReason != "exited with code 137" {
		t.Fatal("fresh retry was not projected", got)
	}
	checkHistoricalHoldIdentity(t, got)
	if err = observer.saveObservation(t.Context(), tr, first); err != nil {
		t.Fatal("fresh attempt did not persist", err)
	}
	// A later Pod snapshot supplies the typed cause for the fresh attempt.
	p.Status.ContainerStatuses[0].State.Terminated.Reason = "OOMKilled"
	after, err := observer.project(t.Context(), tr, retry, []*core.Pod{p})
	if err != nil {
		t.Fatal(err)
	}
	got = reviewBuildStep(t, after)
	t.Logf("after late OOM: attempt=%d reason=%q", got.AttemptCount, got.DisplayReason)
	if got.DisplayReason != "out of memory" {
		t.Errorf("historical hold fact overrode the fresh attempt's OOM: %+v", got)
	}
	if err = observer.saveObservation(t.Context(), tr, after); err != nil {
		t.Fatal(err)
	}
	saved, err := observer.config.Runs.Steps(t.Context(), tr.binding.RunID)
	if err != nil {
		t.Fatal(err)
	}
	if step := reviewBuildStep(t, Observation{Steps: saved}); step.DisplayReason != "out of memory" {
		t.Errorf("persisted wrong retry diagnosis: %q", step.DisplayReason)
	}
}

func reviewBuildStep(t *testing.T, out Observation) stepmodel.RunStep {
	t.Helper()
	for _, step := range out.Steps {
		if step.Path == "build" {
			return step
		}
	}
	t.Fatal("missing build step")
	return stepmodel.RunStep{}
}

func warmRetryAfterEndedHold(t *testing.T) (*Executor, *tracking, *wf.Workflow, *core.Pod) {
	t.Helper()
	w, plan, h, before := endedBuildHold(t)
	retry, _, err := planFromStep(t.Context(), w, fromStepInput{plan, h, "gen", nil})
	if err != nil {
		t.Fatal("production planner rejected native retry", err)
	}
	if err = bindUpstreamAttempts(retry, "cycle-1"); err != nil {
		t.Fatal(err)
	}
	if _, ok := retry.Status.Nodes["build"]; ok {
		t.Fatal("planner did not reset failed dependency")
	}
	runs := statefake.NewRuns(func() time.Time { return time.Unix(200, 0) })
	r := stateport.Run{Origin: model.RunOrigin{RunCause: model.RunCause{AssistRequested: true}, Assisted: true, WorkflowUID: string(w.UID)}, HasAdmission: true, Admission: admissioncontract.PreparedView{Plan: plan}}
	r.ID, r.Status = "warm-hold-review", stepmodel.RunRunning
	r.Assistance.Cycles = []model.AssistCycle{{Sequence: 1, Actor: "fixer", NativeUID: string(w.UID)}}
	runs.SeedRun(r)
	runs.SeedNodes(r.ID, before.Nodes)
	runs.SeedSteps(r.ID, before.Steps)
	observer := newTestExecutor(t, Config{Runs: runs, Progress: runs})
	if err = observer.openUpstreamAttempts(t.Context(), r.ID, retry, upstreamRetry{Operation: "cycle-1"}); err != nil {
		t.Fatal(err)
	}
	tr := &tracking{binding: nativebinding.RunBinding{RunID: r.ID}, plan: plan, previous: before.Steps, previousNodes: before.Nodes}
	// The warm observer can miss all intermediate snapshots of a short retry.
	fresh := w.Status.Nodes["build"]
	fresh.StartedAt, fresh.FinishedAt = meta.NewTime(time.Unix(200, 0)), meta.NewTime(time.Unix(210, 0))
	fresh.Outputs = &wf.Outputs{ExitCode: new("137")}
	retry.Status.Nodes[fresh.ID] = fresh
	p := pipelineAttemptPod(retry, fresh, "fresh-build-pod")
	p.Status.Phase = core.PodFailed
	p.Status.ContainerStatuses[0].State = core.ContainerState{Terminated: &core.ContainerStateTerminated{ExitCode: 137}}
	return observer, tr, retry, p
}

func endedBuildHold(t *testing.T) (*wf.Workflow, admissioncontract.Plan, model.LiveHold, Observation) {
	t.Helper()
	w, plan, h := upstreamGraph()
	w.Namespace = "ci"
	// A completed failed hold is a dependency of another live held step.
	// Native continueOn permits that graph; gen remains the passed retry root.
	w.Spec.Templates[0].DAG.Tasks[2].ContinueOn = &wf.ContinueOn{Failed: true}
	w.Spec.Templates[1].Container = &core.Container{Image: "example.test/build:1", Command: []string{"false"}}
	if err := wrapHold(t.Context(), nativeLeaf{template: &w.Spec.Templates[1]}, nativebinding.Preparation{Assist: true, HelperImage: "example.test/helper:1"}); err != nil {
		t.Fatal(err)
	}
	old := w.Status.Nodes["build"]
	old.Phase = wf.NodeFailed
	old.StartedAt, old.FinishedAt = meta.NewTime(time.Unix(110, 0)), meta.NewTime(time.Unix(120, 0))
	p := pipelineAttemptPod(w, old, "old-build-pod")
	p.Status.Phase = core.PodFailed
	p.Status.ContainerStatuses[0].State = core.ContainerState{Terminated: &core.ContainerStateTerminated{ExitCode: 2}}
	old.Outputs = &wf.Outputs{Parameters: []wf.Parameter{{Name: w.Spec.Templates[1].Outputs.Parameters[0].Name, Value: wf.AnyStringPtr(`{"pod_uid":"old-build-pod","generation":1,"original_exit":2,"reason":"hold released"}`)}}}
	w.Status.Nodes[old.ID] = old
	before, err := Project(t.Context(), Projection{Plan: plan, Workflow: w, Pods: []*core.Pod{p}})
	if err != nil {
		t.Fatal(err)
	}
	if got := reviewBuildStep(t, before); got.DisplayReason != "exited with code 2" || got.FailureClass != stepmodel.FailureAuthor || len(got.Diagnostic.FailureFacts) == 0 || !got.Diagnostic.FailureFacts[0].IsHoldEnding() {
		t.Fatal("fixture did not project original hold", got)
	}

	return w, plan, h, before
}

func checkHistoricalHoldIdentity(t *testing.T, step stepmodel.RunStep) {
	t.Helper()
	for _, fact := range step.Diagnostic.FailureFacts {
		if fact.IsHoldEnding() {
			if fact.UID != "old-build-pod" || step.Diagnostic.NativeUID != "fresh-build-pod" {
				t.Fatal("fixture lost historical/current Pod separation", step)
			}
			t.Logf("historical hold UID=%s; current native UID=%s", fact.UID, step.Diagnostic.NativeUID)
			return
		}
	}
	t.Fatal("fixture did not retain historical hold evidence", step)
}
