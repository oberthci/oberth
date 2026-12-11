package argojob_test

import (
	"context"
	"testing"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/argojob"
	nativefake "github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestFromStepPassedCycleAndSavings(t *testing.T) {
	for _, present := range []bool{false, true} {
		t.Run(map[bool]string{false: "deleted Pods", true: "fresh Pods"}[present], func(t *testing.T) {
			checkFromStepPassedCycle(t, present)
		})
	}
}

func checkFromStepPassedCycle(t *testing.T, present bool) {
	t.Helper()
	s, native, id := newUpstreamDurableFixture(t)
	w := native.Object
	pods := []*core.Pod{}
	for key, n := range w.Status.Nodes {
		n.Phase, n.StartedAt, n.FinishedAt = wf.NodeSucceeded, meta.NewTime(time.Unix(200, 0)), meta.NewTime(time.Unix(210, 0))
		n.Outputs = &wf.Outputs{ExitCode: new("0")}
		w.Status.Nodes[key] = n
		if n.Type == wf.NodeTypePod && present {
			p := nativePod(w, n, 0)
			p.UID = "fresh-" + p.UID
			pods = append(pods, p)
		}
	}
	w.Status.Phase, w.Status.FinishedAt = wf.WorkflowSucceeded, meta.NewTime(compositionClock())
	svc := conditionalService(t, s, s)
	cache := &nativefake.Cache{WorkflowObject: w, PodObjects: pods}
	config := argojob.Config{Runs: s, Progress: s, Workflows: native, Pods: &nativefake.Pods{}, Cache: cache, Now: compositionClock, Reporter: &reportSpy{HoldResultFunc: svc.ObserveHold, FinishedFunc: func(ctx context.Context, id string, o argojob.Observation) error {
		return svc.Finished(ctx, service.FinishedRun{RunID: id, Status: o.Status, NativePhase: &o.Phase, Reason: o.Reason, Detail: o.Detail, Failure: o.Failure})
	}}}
	// Recover the durable restart receipts without relying on the dispatcher's memory.
	observer := argojob.New(config)
	compositionOK(t, observer.RecoverChildrenForTest(t.Context()))
	observer.ProcessForTest(t.Context(), w.Name)
	r, err := s.Run(t.Context(), id)
	compositionOK(t, err)
	if r.Status != stepmodel.RunPassed || len(r.Assistance.Cycles) != 1 || r.Assistance.Cycles[0].Outcome != "passed" || r.Assistance.Cycles[0].Exit == nil || *r.Assistance.Cycles[0].Exit != 0 {
		t.Fatal("successful upstream retry did not close accepted cycle as passed", r.Status, r.Assistance.Cycles)
	}
	stats, err := s.AssistStats(t.Context(), stateport.AssistStatsFilter{Since: time.Unix(0, 0), Until: compositionClock().Add(time.Hour)})
	compositionOK(t, err)
	checkFromStepSavings(t, stats.Totals)
}

func checkFromStepSavings(t *testing.T, c model.AssistStatsCounts) {
	t.Helper()
	if c.Resumes != 1 || c.TimeSavedResumes != 1 || c.TimeSavedUnknown != 0 || c.TimeSavedSeconds == nil || *c.TimeSavedSeconds != 20 || c.ResumesByFromStep["gen"] != 1 {
		t.Fatalf("upstream pass lost savings: %+v", c)
	}
	t.Logf("saved_i=%.0f seconds; known=%d; unknown=%d", *c.TimeSavedSeconds, c.TimeSavedResumes, c.TimeSavedUnknown)
}
