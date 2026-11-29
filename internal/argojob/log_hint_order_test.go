package argojob_test

import (
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/stepmodel"
	core "k8s.io/api/core/v1"
)

func TestLogHintsFollowLatestContainerObservation(t *testing.T) {
	t.Parallel()
	w := nativeWorkflow()
	n := nativeNode("one", ".build", wf.NodePending, 1)
	p := nativePod(w, n, 0)
	in := argojob.Projection{Workflow: w, Plan: admissioncontract.Plan{Entries: []admissioncontract.PlanEntry{{Path: "build"}}}, Pods: []*core.Pod{p}}
	// Native Pod and node updates may repeat a startup observation. Returning
	// to main must refresh its position even when that selector is retained.
	for _, container := range []string{"init", "main", "init", "main"} {
		p.Status.InitContainerStatuses = nil
		if container == "init" {
			p.Status.Phase = core.PodPending
			p.Status.ContainerStatuses[0].State = core.ContainerState{Waiting: &core.ContainerStateWaiting{Reason: "PodInitializing"}}
			p.Status.InitContainerStatuses = []core.ContainerStatus{{Name: "init", State: core.ContainerState{Waiting: &core.ContainerStateWaiting{Reason: "ContainerCreating"}}}}
			n.Phase = wf.NodePending
		} else {
			p.Status.Phase = core.PodRunning
			p.Status.ContainerStatuses[0].State = core.ContainerState{Running: &core.ContainerStateRunning{}}
			n.Phase = wf.NodeRunning
		}
		w.Status.Nodes[n.ID] = n
		out := project(t, in)
		logs := out.Steps[0].Logs
		if len(logs) == 0 || logs[len(logs)-1].Container != container || len(logs) > 2 {
			t.Fatal("latest container observation lost", container, logs)
		}
		in.Previous, in.PreviousNodes = out.Steps, out.Nodes
	}
}

func TestTerminalLogHintSurvivesStaleStartup(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"init", "image"} {
		t.Run(kind, func(t *testing.T) {
			w := nativeWorkflow()
			n := nativeNode("one", ".build", wf.NodeFailed, 1)
			w.Status.Nodes[n.ID] = n
			p := nativePod(w, n, 123)
			in := argojob.Projection{Workflow: w, Plan: admissioncontract.Plan{Entries: []admissioncontract.PlanEntry{{Path: "build"}}}, Pods: []*core.Pod{p}}
			finished := project(t, in)
			in.Previous, in.PreviousNodes = finished.Steps, finished.Nodes
			p.Status.Phase = core.PodPending
			p.Status.ContainerStatuses[0].State = core.ContainerState{Waiting: &core.ContainerStateWaiting{Reason: "ImagePullBackOff"}}
			if kind == "init" {
				p.Status.ContainerStatuses[0].State.Waiting.Reason = "PodInitializing"
				p.Status.InitContainerStatuses = []core.ContainerStatus{{Name: "init", State: core.ContainerState{Waiting: &core.ContainerStateWaiting{Reason: "ContainerCreating"}}}}
			}
			for _, phase := range []wf.NodePhase{wf.NodePending, wf.NodeFailed} {
				n.Phase = phase
				w.Status.Nodes[n.ID] = n
				out := project(t, in)
				step := out.Steps[0]
				if step.DisplayReason != "exited with code 123" || step.Logs[len(step.Logs)-1].Container != "main" {
					t.Fatal("terminal failure source replaced by stale startup", step)
				}
				in.Previous, in.PreviousNodes = out.Steps, out.Nodes
			}
		})
	}
}

func TestRetainedFailureKeepsOlderAttemptHintsCurrent(t *testing.T) {
	t.Parallel()
	w := nativeWorkflow()
	old, latest := nativeNode("old", ".build(0)", wf.NodeFailed, 1), nativeNode("new", ".build(1)", wf.NodeFailed, 2)
	w.Status.Nodes = wf.Nodes{
		"retry": {ID: "retry", Name: w.Name + ".build", Type: wf.NodeTypeRetry, Children: []string{old.ID, latest.ID}},
		old.ID:  old, latest.ID: latest,
	}
	oldPod, latestPod := nativePod(w, old, 7), nativePod(w, latest, 123)
	waiting := []core.ContainerStatus{{Name: "init", State: core.ContainerState{Waiting: &core.ContainerStateWaiting{Reason: "ContainerCreating"}}}}
	oldPod.Status.Phase, oldPod.Status.InitContainerStatuses = core.PodPending, waiting
	oldPod.Status.ContainerStatuses[0].State = core.ContainerState{Waiting: &core.ContainerStateWaiting{Reason: "PodInitializing"}}
	in := argojob.Projection{Workflow: w, Plan: admissioncontract.Plan{Entries: []admissioncontract.PlanEntry{{Path: "build"}}}, Pods: []*core.Pod{oldPod, latestPod}}
	previous := project(t, in)
	in.Previous, in.PreviousNodes = previous.Steps, previous.Nodes
	oldPod.Status.Phase, oldPod.Status.InitContainerStatuses = core.PodFailed, nil
	oldPod.Status.ContainerStatuses[0].State = core.ContainerState{Terminated: &core.ContainerStateTerminated{ExitCode: 7}}
	latestPod.Status.Phase, latestPod.Status.InitContainerStatuses = core.PodPending, waiting
	latestPod.Status.ContainerStatuses[0].State = core.ContainerState{Waiting: &core.ContainerStateWaiting{Reason: "PodInitializing"}}
	out := project(t, in)
	step := out.Steps[0]
	if step.DisplayReason != "exited with code 123" {
		t.Fatal("latest terminal diagnosis lost", step)
	}
	last := map[string]string{}
	for _, hint := range step.Logs {
		last[hint.NodeID] = hint.Container
	}
	if last[old.ID] != "main" || last[latest.ID] != "main" {
		t.Fatal("retaining the latest failure froze an older attempt hint", step.Logs)
	}
}

func TestReviewTerminalNodeBeforeMainExit(t *testing.T) {
	t.Parallel()
	w := nativeWorkflow()
	n := nativeNode("one", ".build", wf.NodePending, 1)
	p := nativePod(w, n, 123)
	p.Status.Phase = core.PodPending
	p.Status.ContainerStatuses[0].State = core.ContainerState{Waiting: &core.ContainerStateWaiting{Reason: "PodInitializing"}}
	p.Status.InitContainerStatuses = []core.ContainerStatus{{Name: "init", State: core.ContainerState{Waiting: &core.ContainerStateWaiting{Reason: "ContainerCreating"}}}}
	in := argojob.Projection{Workflow: w, Plan: admissioncontract.Plan{Entries: []admissioncontract.PlanEntry{{Path: "build"}}}, Pods: []*core.Pod{p}}
	w.Status.Nodes[n.ID] = n
	previous := project(t, in)
	in.Previous, in.PreviousNodes = previous.Steps, previous.Nodes
	n.Phase = wf.NodeFailed
	w.Status.Nodes[n.ID] = n
	previous = project(t, in)
	if previous.Complete || previous.Steps[0].DisplayReason != "failed before starting" || previous.Steps[0].HasAuthoredExit() {
		t.Fatal("expected provisional terminal startup snapshot", previous)
	}
	in.Previous, in.PreviousNodes = previous.Steps, previous.Nodes
	p.Status.Phase = core.PodFailed
	p.Status.InitContainerStatuses = []core.ContainerStatus{{Name: "init", State: core.ContainerState{Terminated: &core.ContainerStateTerminated{ExitCode: 0}}}}
	p.Status.ContainerStatuses[0].State = core.ContainerState{Terminated: &core.ContainerStateTerminated{ExitCode: 123}}
	current := project(t, in)
	step := current.Steps[0]
	if !current.Complete || step.DisplayReason != "exited with code 123" || !step.HasAuthoredExit() || len(step.Logs) == 0 || step.Logs[len(step.Logs)-1].Container != "main" {
		t.Fatalf("generic startup did not yield to confirmed main exit: previous=%+v current=%+v", in.Previous[0], step)
	}
	if current.Failure == nil || current.Failure.Class != stepmodel.FailureAuthor || current.Failure.Retry.Action != stepmodel.RetryNone {
		t.Fatal("provisional infrastructure retry survived command exit", current.Failure)
	}
}
