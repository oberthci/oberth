package argojob_test

import (
	"testing"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// Reconstructs the review's real ApplyResume -> Project -> SQLite regression.
func TestReviewTerminalResumeContainerNeverStarted(t *testing.T) {
	checkTerminalResumeContainer(t, wf.NodeError, nil, 0)
}

func TestTerminalResumeStatsContainerEvidence(t *testing.T) {
	t.Parallel()
	for _, phase := range []wf.NodePhase{wf.NodeRunning, wf.NodeSucceeded, wf.NodeFailed} {
		t.Run(string(phase), func(t *testing.T) {
			t.Parallel()
			checkTerminalResumeContainer(t, phase, new(time.Minute), 1)
		})
	}
	t.Run("carried-container", func(t *testing.T) {
		t.Parallel()
		checkTerminalResumeContainer(t, wf.NodeError, new(-time.Hour), 0)
	})
}

func checkTerminalResumeContainer(t *testing.T, phase wf.NodePhase, start *time.Duration, want int) {
	t.Helper()
	s, in, native, pods := resumeRecoveryFixture(t)
	compositionOK(t, newTestExecutor(t, resumeRecoveryConfig(s, native, pods)).ApplyResume(t.Context(), in.RunID))
	r, err := s.Run(t.Context(), in.RunID)
	compositionOK(t, err)
	w := resumeStatsWorkflow(native.Object, r.CreatedAt, phase)
	pod, timing := resumeStatsContainer(w, r, start)
	o, err := argojob.Project(t.Context(), argojob.Projection{RunID: r.ID, Plan: r.Admission.Plan, Workflow: w, Pods: []*core.Pod{pod}})
	compositionOK(t, err)
	assertResumeStatsProjection(t, o, r.CreatedAt, start == nil)
	compositionOK(t, s.SaveProgress(t.Context(), r.ID, stateport.Progress{Steps: o.Steps}))
	compositionOK(t, s.SaveNativeTiming(t.Context(), stateport.NativeTimingBatch{RunID: r.ID, Workflow: timing, Steps: map[string]stepmodel.NativeTiming{"b": timing}}))
	if phase != wf.NodeRunning {
		r, err = s.Run(t.Context(), r.ID)
		compositionOK(t, err)
		compositionOK(t, s.Finish(t.Context(), stateport.Action{}, stateport.RunUpdate{ID: r.ID, Revision: r.Revision, Status: o.Status}))
	}
	stats, err := s.AssistStats(t.Context(), stateport.AssistStatsFilter{Repositories: []string{r.Repo}, Since: r.CreatedAt.Add(-3 * time.Hour), Until: r.CreatedAt.Add(24 * time.Hour)})
	compositionOK(t, err)
	t.Logf("resumes=%d steps continued after a resume=%d", stats.Totals.Resumes, stats.Totals.StepsContinued)
	if stats.Totals.Resumes != 1 || stats.Totals.StepsContinued != want || len(stats.Repositories) != 1 || stats.Repositories[0].StepsContinued != want {
		t.Fatalf("want %d observed container starts: %+v", want, stats)
	}
}

func resumeStatsWorkflow(native *wf.Workflow, created time.Time, phase wf.NodePhase) *wf.Workflow {
	w := native.DeepCopy()
	// The fixture's original native clock is later than the successor clock.
	// Move every carried endpoint before acceptance so it cannot hide this bug.
	for id, node := range w.Status.Nodes {
		node.StartedAt = meta.NewTime(created.Add(-2 * time.Hour))
		node.FinishedAt = meta.NewTime(created.Add(-time.Hour))
		w.Status.Nodes[id] = node
	}
	node := resumeNode(w, "2", "b", phase)
	node.StartedAt = meta.NewTime(created.Add(time.Minute))
	node.FinishedAt = meta.NewTime(created.Add(2 * time.Minute))
	w.Status.Nodes[node.ID] = node
	w.Status.Phase, w.Status.FinishedAt = wf.WorkflowFailed, node.FinishedAt
	if phase == wf.NodeRunning {
		w.Status.Phase, w.Status.FinishedAt = wf.WorkflowRunning, meta.Time{}
		node.FinishedAt = meta.Time{}
		w.Status.Nodes[node.ID] = node
	}
	return w
}

func resumeStatsContainer(w *wf.Workflow, r stateport.Run, start *time.Duration) (*core.Pod, stepmodel.NativeTiming) {
	node := w.Status.Nodes[w.Name+"-2"]
	pod := resumePod(w, node, core.PodFailed)
	pod.Namespace = w.Namespace
	pod.Annotations = map[string]string{"workflows.argoproj.io/node-id": node.ID, "workflows.argoproj.io/node-name": node.Name}
	pod.Status.ContainerStatuses = []core.ContainerStatus{{Name: "main", State: core.ContainerState{Waiting: &core.ContainerStateWaiting{Reason: "ContainerCreating"}}}}
	timing := stepmodel.NativeTiming{WorkflowUID: r.Origin.NativeUID(), Process: "review", Sequence: 1,
		Attempts: []stepmodel.NativeAttemptTiming{{NodeID: node.ID, PodUID: string(pod.UID), ControllerStarted: new(node.StartedAt.Time), Containers: []stepmodel.NativeContainerTiming{{Name: "main"}}}}}
	if start != nil {
		at := r.CreatedAt.Add(*start)
		timing.Attempts[0].Containers[0].Started = new(at)
		pod.Status.ContainerStatuses[0].State = core.ContainerState{Running: &core.ContainerStateRunning{StartedAt: meta.NewTime(at)}}
		if node.Phase != wf.NodeRunning {
			pod.Status.ContainerStatuses[0].State = core.ContainerState{Terminated: &core.ContainerStateTerminated{StartedAt: meta.NewTime(at), FinishedAt: node.FinishedAt, ExitCode: 1}}
			if node.Phase == wf.NodeSucceeded {
				pod.Status.ContainerStatuses[0].State.Terminated.ExitCode = 0
			}
		}
	}
	return pod, timing
}

func assertResumeStatsProjection(t *testing.T, o argojob.Observation, created time.Time, startup bool) {
	t.Helper()
	seen := false
	for _, step := range o.Steps {
		if step.Path == "b" {
			seen = true
			if startup {
				assertResumeStartupFailure(t, step)
			}
			t.Logf("resumed step status=%s reason=%q started=%v authored-exit=%v", step.Status, step.DisplayReason, step.StartedAt, step.HasAuthoredExit())
		} else if step.StartedAt != nil && !step.StartedAt.Before(created) {
			t.Fatalf("carried step has successor timestamp: %+v", step)
		}
	}
	if !seen {
		t.Fatal("resumed step missing")
	}
}

func assertResumeStartupFailure(t *testing.T, step stepmodel.RunStep) {
	t.Helper()
	if step.Status != stepmodel.StepFailed || step.DisplayReason != "failed before starting" || step.StartedAt == nil || step.HasAuthoredExit() {
		t.Fatalf("startup failure did not reproduce review: %+v", step)
	}
}
