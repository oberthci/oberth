package argojob_test

import (
	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/argojob"
	nativefake "github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	statefake "github.com/oberthci/oberth/internal/stateport/fake"
	"github.com/oberthci/oberth/internal/stepmodel"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"strings"
	"testing"
)

func terminalSuccessorPlan(t *testing.T) (argojob.ResumeInput, argojob.ResumePlan) {
	t.Helper()
	f := upstreamResumeFixture(t)
	original := f.config.Workflows.(*nativefake.Workflows).Object.DeepCopy()
	compositionOK(t, newTestExecutor(t, f.config).HoldResume(t.Context(), f.request))
	w := f.config.Workflows.(*nativefake.Workflows).Object.DeepCopy()
	// The upstream rerun completes its producers but later ends in failure.
	for id, n := range original.Status.Nodes {
		n.Phase, n.Outputs = wf.NodeSucceeded, &wf.Outputs{ExitCode: new("0")}
		if id == "held" || id == w.Name {
			n.Phase, n.Outputs = wf.NodeFailed, &wf.Outputs{ExitCode: new("7")}
		}
		n.StartedAt, n.FinishedAt = meta.NewTime(resumeNow()), meta.NewTime(resumeNow())
		w.Status.Nodes[id] = n
	}
	w.Status.Phase, w.Status.FinishedAt, w.Finalizers = wf.WorkflowFailed, meta.NewTime(resumeNow()), nil
	old, err := f.config.Runs.Run(t.Context(), f.request.Binding.RunID)
	compositionOK(t, err)
	in := argojob.ResumeInput{Predecessor: f.request.Binding, Sealed: old.Admission, Workflow: w, RunID: "successor", Commit: strings.Repeat("f", 40), Now: resumeNow()}
	plan, err := argojob.PlanResume(t.Context(), in)
	compositionOK(t, err)
	// Verify that a producer eligible for upstream repair survives terminal retry.
	armed := false
	for _, e := range in.Sealed.Plan.Entries {
		if e.Path == "gen" {
			armed = e.HoldArmed && e.HoldEligible
		}
	}
	if !armed {
		t.Fatal("fixture producer is not armed")
	}
	return in, plan
}

func TestReviewUpstreamCycleDoesNotLeakToTerminalSuccessor(t *testing.T) {
	in, plan := terminalSuccessorPlan(t)
	for _, keep := range []bool{false, true} {
		name := "without-predecessor-marker"
		if keep {
			name = "inherited-predecessor-marker"
		}
		t.Run(name, func(t *testing.T) {
			next := plan.Workflow.DeepCopy()
			if !keep {
				delete(next.Annotations, "oberth.ci/upstream-attempts")
			}
			checkSuccessorOpening(t, in, next)
		})
	}
}

func checkSuccessorOpening(t *testing.T, in argojob.ResumeInput, next *wf.Workflow) {
	t.Helper()
	observed, err := argojob.Project(t.Context(), argojob.Projection{Plan: in.Sealed.Plan, Workflow: next})
	compositionOK(t, err)
	attempts := map[string]int{}
	for _, n := range observed.Nodes {
		if n.NodeID == "gen" {
			attempts[n.NodeID] = n.Attempt + 1
			t.Logf("carried producer: attempt=%d restart_cycle=%d", n.Attempt, n.RestartCycle)
		}
	}
	if len(attempts) != 1 {
		t.Fatal("missing carried producer")
	}
	r := stateport.Run{Origin: model.RunOrigin{RunCause: model.RunCause{AssistRequested: true}, Assisted: true, ResumedFrom: in.Predecessor.RunID, ResumeUID: string(next.UID)}, HasAdmission: true, Admission: in.Sealed}
	r.ID, r.Status = in.RunID, stepmodel.RunRunning
	// Assistance sequence is scoped to the successor run, beginning at one.
	r.Assistance.Cycles = []model.AssistCycle{{Sequence: 1, Actor: "fixer", NativeUID: string(next.UID)}}
	runs := statefake.NewRuns(compositionClock)
	runs.SeedRun(r)
	runs.SeedNodes(r.ID, observed.Nodes)
	if err = runs.OpenNodeAttempts(t.Context(), r.ID, 1, attempts); err != nil {
		t.Fatalf("first upstream restart on terminal successor conflicts with predecessor cycle: %v", err)
	}
}
