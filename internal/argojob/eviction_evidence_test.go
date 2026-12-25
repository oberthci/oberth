package argojob_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/argojob"
	nativefake "github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/runlog"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"github.com/oberthci/oberth/internal/store"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
)

// An armed plan with an unarmed running sibling keeps its evidence through an
// Executor rebuild over the same store when the sibling keeps its Pod.
func TestArmedRunRestartKeepsSiblingPodEvidence(t *testing.T) {
	t.Parallel()
	for _, boundary := range []string{"same-pod", "new-uid", "failed-pod-restart"} {
		t.Run(boundary, func(t *testing.T) {
			t.Parallel()
			f := newEvictionFixture(t)
			first := f.buildPod("build-pod-one")
			first.Status.Phase = core.PodRunning
			first.Status.ContainerStatuses = []core.ContainerStatus{{Name: "main", State: core.ContainerState{Running: &core.ContainerStateRunning{StartedAt: meta.NewTime(compositionClock())}}}}
			f.observe(t, wf.NodeRunning, 0, first)
			f.assertProvenBeforeRestart(t)
			final, restarts := f.buildPod("build-pod-one"), int32(0)
			switch boundary {
			case "new-uid":
				final.UID = "build-pod-two"
			case "failed-pod-restart":
				restarts = 1
			}
			f.finish(t, restarts, final)
			if boundary == "same-pod" {
				f.assertKeptEvidence(t)
				return
			}
			f.assertPodReplacedBuild(t)
		})
	}
}

func (f *evictionFixture) assertProvenBeforeRestart(t *testing.T) {
	t.Helper()
	build := f.nodes(t)["build"]
	if build.PodUID != "build-pod-one" || !build.PodContinuity || build.PodRestarted {
		t.Fatal("running sibling Pod was not proven before the restart", build)
	}
}

func (f *evictionFixture) assertKeptEvidence(t *testing.T) {
	t.Helper()
	build, r := f.nodes(t)["build"], f.run(t)
	if build.PodUID != "build-pod-one" || build.PodReplaced || build.PodRestarted || !build.PodContinuity {
		t.Fatal("restart lost the proven sibling Pod", build)
	}
	if r.Origin.AssistanceExclusion != (model.AssistanceExclusion{}) || r.Origin.Assisted || r.Origin.HoldExcluded || r.Status != stepmodel.RunPassed {
		t.Fatal("kept Pod did not stay evidence", r.Status, r.Origin)
	}
}

func (f *evictionFixture) assertPodReplacedBuild(t *testing.T) {
	t.Helper()
	r := f.run(t)
	if r.Origin.AssistanceExclusion != (model.AssistanceExclusion{Reason: model.AssistancePodReplaced, Step: "build"}) || !r.Origin.HoldExcluded || r.Origin.Assisted || r.Status != stepmodel.RunPassed {
		t.Fatal("unassisted pass must be excluded as 'pod replaced · build'", r.Status, r.Origin, f.nodes(t)["build"])
	}
}

// The first Pod is evicted for disk pressure before main starts. Argo restarts
// it under the same name with a new UID across a server restart; the run stays
// unassisted, is excluded as "pod replaced" and keeps the eviction cause stored.
func TestEvictedSiblingReplacementExcludesArmedRun(t *testing.T) {
	t.Parallel()
	f := newEvictionFixture(t)
	evicted := f.buildPod("build-pod-one")
	evicted.Status.Phase, evicted.Status.Reason = core.PodFailed, "Evicted"
	evicted.Status.Message = "The node was low on resource: ephemeral-storage. Threshold quantity: 1Gi, available: 512Mi. "
	evicted.Status.ContainerStatuses = []core.ContainerStatus{{Name: "main", State: core.ContainerState{Waiting: &core.ContainerStateWaiting{Reason: "PodInitializing"}}}}
	f.observe(t, wf.NodePending, 0, evicted)
	replacement := f.buildPod("build-pod-two")
	replacement.CreationTimestamp = meta.NewTime(compositionClock().Add(time.Minute))
	f.finish(t, 1, replacement)
	build := f.nodes(t)["build"]
	if !build.PodRestarted || !build.PodReplaced || build.PodUID != "build-pod-two" || build.Status != stepmodel.StepPassed {
		t.Fatal("eviction and replacement were not both recorded", build)
	}
	f.assertPodReplacedBuild(t)
	f.assertPassedOnce(t)
	f.assertStoredEviction(t)
}

func (f *evictionFixture) assertPassedOnce(t *testing.T) {
	t.Helper()
	steps, err := f.store.Steps(t.Context(), f.prepared.View().RunID)
	compositionOK(t, err)
	for _, step := range steps {
		if step.Path == "build" {
			if step.Status != stepmodel.StepPassed || step.AttemptCount != 1 {
				t.Fatal("replaced step must pass once", step)
			}
			return
		}
	}
	t.Fatal("missing build step")
}

func (f *evictionFixture) assertStoredEviction(t *testing.T) {
	t.Helper()
	timing, err := f.store.RunTiming(t.Context(), f.prepared.View().RunID, []string{"build"})
	compositionOK(t, err)
	attempts := timing.Steps["build"].Attempts
	if len(attempts) != 2 || !attempts[0].Evicted || attempts[0].EvictionResource != "disk_pressure" || attempts[0].PodUID != "build-pod-one" || attempts[1].PodUID != "build-pod-two" || attempts[1].Evicted {
		t.Fatal("stored timing lost the eviction cause", attempts)
	}
	found := false
	for _, c := range attempts[0].Containers {
		if c.Name == "main" {
			found = true
			if c.Started != nil || c.CommandStarted != nil {
				t.Fatal("evicted main must never have started", c)
			}
		}
	}
	if !found {
		t.Fatal("missing main container")
	}
}

type evictionFixture struct {
	store    *store.Store
	native   *nativefake.Workflows
	config   argojob.Config
	prepared *admissioncontract.PreparedAdmission
	armed    *core.Pod
}

func newEvictionFixture(t *testing.T) *evictionFixture {
	t.Helper()
	p := evictionAdmission(t)
	for _, e := range p.View().Plan.Entries {
		if e.HoldArmed != (e.Path == "armed") {
			t.Fatal("fixture must arm only the armed step", p.View().Plan.Entries)
		}
	}
	s := compositionStore(t)
	registerCompositionRepository(t, s, p.View().Repository)
	request := requestForProgress()
	request.Assist = new(true)
	_, err := s.AcceptBatch(t.Context(), stateport.BatchAcceptance{ReceiveID: request.ReceiveID, Repository: request.Repo, Actor: request.Actor, Runs: []stateport.Acceptance{{Request: request, Prepared: p}}})
	compositionOK(t, err)
	native := &nativefake.Workflows{}
	f := &evictionFixture{store: s, native: native, prepared: p, config: argojob.Config{Workflows: native, Runs: s, Progress: s, Timing: s, Now: compositionClock}}
	_, err = newTestExecutor(t, f.config).Create(t.Context(), p)
	compositionOK(t, err)
	f.armed = f.pod("armed", "armed-pod")
	return f
}

func (f *evictionFixture) nodeID(step string) string { return f.native.Object.Name + "-" + step }

func (f *evictionFixture) pod(step, uid string) *core.Pod {
	w := f.native.Object
	n := wf.NodeStatus{ID: f.nodeID(step), Name: w.Name + "." + step}
	p := nativePod(w, n, 0)
	p.Name, p.UID = w.Name+"-"+step, types.UID(uid)
	p.CreationTimestamp = meta.NewTime(compositionClock())
	p.Spec.NodeName = "build-node"
	p.Status.Phase = core.PodSucceeded
	started := meta.NewTime(compositionClock())
	p.Status.ContainerStatuses = []core.ContainerStatus{{Name: "main", State: core.ContainerState{Terminated: &core.ContainerStateTerminated{ExitCode: 0, StartedAt: started, FinishedAt: started}}}}
	return p
}

func (f *evictionFixture) buildPod(uid string) *core.Pod { return f.pod("build", uid) }

func (f *evictionFixture) status(phase wf.WorkflowPhase, build wf.NodePhase, restarts int32) {
	w := f.native.Object
	at := meta.NewTime(compositionClock())
	node := func(step string, phase wf.NodePhase) wf.NodeStatus {
		n := wf.NodeStatus{ID: f.nodeID(step), Name: w.Name + "." + step, DisplayName: step, Type: wf.NodeTypePod, TemplateName: step, BoundaryID: w.Name, Phase: phase, StartedAt: at, HostNodeName: "build-node"}
		if phase.Fulfilled(nil) {
			n.FinishedAt, n.Outputs = at, &wf.Outputs{ExitCode: new("0")}
		}
		return n
	}
	armed, sibling := node("armed", wf.NodeSucceeded), node("build", build)
	sibling.FailedPodRestarts = restarts
	root := wf.NodeStatus{ID: w.Name, Name: w.Name, DisplayName: w.Name, Type: wf.NodeTypeDAG, TemplateName: "pipeline", Phase: wf.NodeRunning, StartedAt: at, Children: []string{armed.ID, sibling.ID}}
	if phase == wf.WorkflowSucceeded {
		root.Phase, root.FinishedAt = wf.NodeSucceeded, at
	}
	w.Status = wf.WorkflowStatus{Phase: phase, StartedAt: at, Nodes: wf.Nodes{root.ID: root, armed.ID: armed, sibling.ID: sibling}}
	if phase == wf.WorkflowSucceeded {
		w.Status.FinishedAt = at
	}
}

// observe runs one Executor until its first evidence commit, then stops it.
func (f *evictionFixture) observe(t *testing.T, build wf.NodePhase, restarts int32, pod *core.Pod) {
	t.Helper()
	f.status(wf.WorkflowRunning, build, restarts)
	f.deliver(t, pod)
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		c := f.config
		c.Progress = cancelAfterRestartEvidence{Store: f.store, cancel: cancel}
		c.Cache = &nativefake.Cache{WorkflowObject: f.native.Object, PodObjects: []*core.Pod{f.armed, pod}}
		c.Reporter = &reportSpy{FinishedFunc: func(context.Context, string, argojob.Observation) error {
			return errors.New("running workflow finished")
		}}
		if err := newTestExecutor(t, c).Run(ctx); !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
			t.Fatal(err)
		}
	})
}

// finish builds a new Executor over the same store and observes the final Pod.
func (f *evictionFixture) finish(t *testing.T, restarts int32, pod *core.Pod) {
	t.Helper()
	f.status(wf.WorkflowSucceeded, wf.NodeSucceeded, restarts)
	svc := conditionalService(t, f.store, f.store)
	calls := 0
	var finishErr error
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		c := f.config
		c.Cache = &nativefake.Cache{WorkflowObject: f.native.Object, PodObjects: []*core.Pod{f.armed, pod}}
		c.Reporter = &reportSpy{FinishedFunc: func(ctx context.Context, id string, o argojob.Observation) error {
			defer cancel()
			calls++
			finishErr = svc.Finished(ctx, service.FinishedRun{RunID: id, Status: o.Status, NativePhase: &o.Phase, Reason: o.Reason, Detail: o.Detail, Failure: o.Failure})
			return finishErr
		}}
		if err := newTestExecutor(t, c).Run(ctx); !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
			t.Fatal(err)
		}
	})
	if calls != 1 {
		t.Fatal("native finish was not acknowledged once", calls)
	}
	compositionOK(t, finishErr)
}

// deliver records source receipts for the armed Pod and the given build Pod.
func (f *evictionFixture) deliver(t *testing.T, build *core.Pod) {
	t.Helper()
	directory := t.TempDir()
	logs, err := runlog.Open(t.Context(), directory, 4096)
	compositionOK(t, err)
	for _, p := range []*core.Pod{f.armed, build} {
		identity, err := argojob.DeliveryIdentity(f.native.Object, p)
		compositionOK(t, err)
		identity.Kind, identity.Delivered = "source", true
		identity.StartedAt, identity.FinishedAt = compositionClock(), compositionClock()
		compositionOK(t, logs.RecordInfrastructure(t.Context(), identity))
	}
	t.Cleanup(func() { compositionOK(t, logs.Close()) })
	f.config.Infrastructure = logs
}

func (f *evictionFixture) nodes(t *testing.T) map[string]stateport.Node {
	t.Helper()
	nodes, err := f.store.Nodes(t.Context(), f.prepared.View().RunID)
	compositionOK(t, err)
	out := map[string]stateport.Node{}
	for _, n := range nodes {
		out[n.Path] = n
	}
	return out
}

func (f *evictionFixture) run(t *testing.T) stateport.Run {
	t.Helper()
	r, err := f.store.Run(t.Context(), f.prepared.View().RunID)
	compositionOK(t, err)
	return r
}

// The armed step can hold; the build step opts out with the author-commit repair mode.
func evictionAdmission(t *testing.T) *admissioncontract.PreparedAdmission {
	t.Helper()
	w := wf.MustUnmarshalWorkflow(`apiVersion: argoproj.io/v1alpha1
kind: Workflow
spec:
  entrypoint: pipeline
  templates:
  - name: pipeline
    dag:
      tasks:
      - {name: armed, template: armed}
      - {name: build, template: build}
  - name: armed
    container: {image: 'oberth.ci/build:1', command: ['true']}
  - name: build
    metadata: {annotations: {oberth.ci/repair: commit}}
    container: {image: 'oberth.ci/build:1', command: ['true']}
`)
	for i := 1; i < len(w.Spec.Templates); i++ {
		w.Spec.Templates[i].Inputs.Artifacts = sourceInput()
	}
	document, err := json.Marshal(w)
	compositionOK(t, err)
	return prepareFixtureAdmission(t, "eviction-evidence", document, true)
}
