package argojob_test

import (
	"testing"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func rootResumeFixture(t *testing.T, kind string) *liveResumeFixture {
	t.Helper()
	p, e, w := fixtureKind(t, kind, nativebinding.Preparation{Assist: true, HelperImage: "oberth.ci/helper:1"})
	if p.View().Plan.Entries[0].Path != "" {
		t.Fatal("fixture did not admit root", p.View().Plan)
	}
	b, err := e.Create(t.Context(), p)
	compositionOK(t, err)
	node := nativeNode("held", "", wf.NodeRunning, 1)
	node.Name, node.TemplateName = b.Workflow.Name, "build"
	w.Object.Status.Nodes = wf.Nodes{node.ID: node}
	w.Object.Status.Phase = wf.WorkflowRunning
	pod := nativePod(w.Object, node, 0)
	pod.Status.Phase = core.PodRunning
	pod.Status.ContainerStatuses[0].State = core.ContainerState{Running: &core.ContainerStateRunning{StartedAt: meta.NewTime(time.Unix(100, 0))}}
	pod.Status.ContainerStatuses[0].Ready = true
	runs := memoryAdmission(t, p)
	r, err := runs.Run(t.Context(), b.RunID)
	compositionOK(t, err)
	r.Origin.AssistRequested = true
	r.Status = stepmodel.RunRunning
	runs.SeedRun(r)
	compositionOK(t, runs.BindWorkflow(t.Context(), stateport.Action{Actor: "operator"}, b))
	pods := &fake.Pods{Object: pod}
	f := &liveResumeFixture{pods: pods, config: argojob.Config{Runs: runs, Progress: runs, Workflows: w, Pods: pods, Cache: &fake.Cache{WorkflowObject: w.Object, PodObjects: []*core.Pod{pod}}, Now: compositionClock}}
	f.request = argojob.HoldResumeRequest{Binding: b, Hold: model.LiveHold{HeldNotice: model.HeldNotice{RunID: b.RunID, NodeID: "held", PodUID: string(pod.UID), Generation: 1, HeldSince: time.Unix(100, 0), TTLSeconds: 1200}, PodName: pod.Name, State: "held", OriginalExit: 7, RemainingMS: 60000}, BeforeResume: f.acceptCycle, BeforeDispatch: f.dispatchCycle}
	pods.ExecFunc = f.transport
	return f
}
func TestAssistResumeRootContainerAndScript(t *testing.T) {
	for _, kind := range []string{"container", "script"} {
		t.Run(kind, func(t *testing.T) {
			f := rootResumeFixture(t, kind)
			e := argojob.New(f.config)
			holds, err := e.Holds(t.Context(), f.request.Binding)
			compositionOK(t, err)
			if len(holds) != 1 || holds[0].Step != "" {
				t.Fatal("root hold not listed", holds)
			}
			f.request.Hold = holds[0]
			compositionOK(t, e.HoldResume(t.Context(), f.request))
			if f.dispatches != 1 || f.writes != 1 {
				t.Fatal("root command was not resumed once", f.dispatches, f.writes)
			}
		})
	}
}
