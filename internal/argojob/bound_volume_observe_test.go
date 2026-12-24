package argojob_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/argowatch"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
	statefake "github.com/oberthci/oberth/internal/stateport/fake"
	"github.com/oberthci/oberth/internal/stepmodel"
	"github.com/oberthci/oberth/internal/store"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	kubefake "k8s.io/client-go/kubernetes/fake"
)

type boundVolumeCache struct {
	*fake.Cache
	nodes []*core.Node
}

func (c boundVolumeCache) ResourceSnapshot() argowatch.ResourceCapacity {
	return argowatch.ObserveResources(c.nodes)
}

type refusedBoundPatch struct{ argojob.Workflows }

func (refusedBoundPatch) Patch(context.Context, argojob.PatchRequest) (*wf.Workflow, error) {
	return nil, errors.New("patch refused")
}

func configureBoundObserver(t *testing.T, c *argojob.Config, f *fake.Workflows, temporary bool) *boundVolumeCache {
	t.Helper()
	in := pinnedWorkspace()
	if temporary {
		in.Nodes[0].Status.Allocatable = in.Nodes[1].Status.Allocatable
	} else {
		splitWorkspace(&in)
	}
	f.Object.Status.Phase = wf.WorkflowRunning
	n := in.Workflow.Status.Nodes["one"]
	n.Name = f.Object.Name
	f.Object.Status.Nodes = wf.Nodes{n.ID: n}
	p := nativePod(f.Object, n, 0)
	p.Status = in.Pods[0].Status
	p.Spec = in.Pods[0].Spec
	cache := &boundVolumeCache{Cache: &fake.Cache{WorkflowObject: f.Object, PodObjects: []*core.Pod{p}}, nodes: in.Nodes}
	if temporary {
		peer := nativePod(f.Object, nativeNode("peer", ".peer", wf.NodeRunning, 1), 0)
		peer.Spec.NodeName, peer.Status.Phase = "small", core.PodRunning
		cache.PodObjects = append(cache.PodObjects, peer)
	}
	c.Cache = cache
	kube := kubefake.NewClientset()
	for claim, pv := range in.WorkspaceVolumes {
		pv = pv.DeepCopy()
		pv.Spec.ClaimRef = &core.ObjectReference{Name: claim, Namespace: "ci", UID: "claim-uid"}
		_, err := kube.CoreV1().PersistentVolumes().Create(t.Context(), pv, meta.CreateOptions{})
		compositionOK(t, err)
		_, err = kube.CoreV1().PersistentVolumeClaims("ci").Create(t.Context(), &core.PersistentVolumeClaim{ObjectMeta: meta.ObjectMeta{Name: claim, Namespace: "ci", UID: "claim-uid"}, Spec: core.PersistentVolumeClaimSpec{VolumeName: pv.Name}}, meta.CreateOptions{})
		compositionOK(t, err)
	}
	c.VolumeClaims, c.Volumes = kube.CoreV1().PersistentVolumeClaims("ci"), kube.CoreV1().PersistentVolumes()
	return cache
}

func observeBoundOnce(t *testing.T, c argojob.Config, name string) {
	t.Helper()
	e := newTestExecutor(t, c)
	compositionOK(t, e.RecoverChildrenForTest(t.Context()))
	e.ProcessForTest(t.Context(), name)
}

type boundObserverProbe struct {
	fault   string
	saved   bool
	reports int
	native  *fake.Workflows
	binding nativebinding.RunBinding
}

func (p *boundObserverProbe) progress(owner *statefake.Runs) *progressProbe {
	return &progressProbe{Runs: owner, save: func(ctx context.Context, id string, value stateport.Progress) error {
		if p.fault == "save" {
			return errors.New("save refused")
		}
		err := owner.SaveProgress(ctx, id, value)
		p.saved = err == nil
		return err
	}}
}

func (p *boundObserverProbe) reporter(t *testing.T) *reportSpy {
	return &reportSpy{FinishedFunc: func(_ context.Context, id string, out argojob.Observation) error {
		p.reports++
		if !p.saved || id != p.binding.RunID || out.Status != stepmodel.RunFailed || out.Reason != "volumes bound to different nodes" || p.native.Object.Spec.Shutdown != wf.ShutdownStrategyTerminate {
			t.Error("refusal was not saved and stopped before finish", p.saved, out, p.native.Object.Spec.Shutdown)
		}
		if p.fault == "finish" {
			return errors.New("finish refused")
		}
		return nil
	}}
}

func (p *boundObserverProbe) checkFirst(t *testing.T) {
	t.Helper()
	if p.fault == "save" || p.fault == "temporary" || p.fault == "patch" {
		if p.reports != 0 || p.native.Patches != 0 {
			t.Fatal("undecided refusal stopped or finished", p.reports, p.native.Patches)
		}
	} else if p.reports != 1 {
		t.Fatal("run did not finish immediately", p.reports)
	}
}

func (p *boundObserverProbe) recover(t *testing.T, c argojob.Config, cache *boundVolumeCache) {
	t.Helper()
	// New observer and no Pod/topology: recover the saved refusal after restart.
	cache.PodObjects = nil
	c.Progress = c.Runs.(*statefake.Runs)
	c.Workflows = p.native
	c.Reporter = &reportSpy{FinishedFunc: func(_ context.Context, _ string, out argojob.Observation) error {
		if out.Status != stepmodel.RunFailed || out.Reason != "volumes bound to different nodes" {
			t.Error("restart lost refusal", out)
		}
		p.reports++
		return nil
	}}
	observeBoundOnce(t, c, p.binding.Workflow.Name)
	if p.reports < 1 || p.native.Object.Spec.Shutdown != wf.ShutdownStrategyTerminate {
		t.Fatal("restart failed to stop and finish", p.reports, p.native.Object.Spec.Shutdown)
	}
}

func TestBoundVolumeObserverStopsAndFinishesBeforeNativeDeadline(t *testing.T) {
	for _, fault := range []string{"", "save", "patch", "finish", "temporary"} {
		t.Run(fault, func(t *testing.T) {
			c, f, b := observationFixture(t)
			cache := configureBoundObserver(t, &c, f, fault == "temporary")
			probe := boundObserverProbe{fault: fault, native: f, binding: b}
			c.Progress = probe.progress(c.Runs.(*statefake.Runs))
			if fault == "patch" {
				c.Workflows = refusedBoundPatch{f}
			}
			c.Reporter = probe.reporter(t)
			observeBoundOnce(t, c, b.Workflow.Name)
			probe.checkFirst(t)
			if fault == "finish" || fault == "patch" {
				probe.recover(t, c, cache)
			}
		})
	}
}

func TestBoundVolumeRefusalPersistsThroughServiceAndStoreReopen(t *testing.T) {
	p, _, native := fixture(t)
	db, path := compositionStorePath(t)
	registerCompositionRepository(t, db, p.View().Repository)
	request := requestForProgress()
	_, err := db.AcceptBatch(t.Context(), stateport.BatchAcceptance{ReceiveID: request.ReceiveID, Repository: request.Repo, Actor: request.Actor, Runs: []stateport.Acceptance{{Request: request, Prepared: p}}})
	compositionOK(t, err)
	c := argojob.Config{Workflows: native, Runs: db, Progress: db, Now: compositionClock}
	b, err := newTestExecutor(t, c).Create(t.Context(), p)
	compositionOK(t, err)
	configureBoundObserver(t, &c, native, false)
	svc := conditionalService(t, db, db)
	c.Reporter = &reportSpy{FinishedFunc: func(ctx context.Context, id string, o argojob.Observation) error {
		return svc.Finished(ctx, service.FinishedRun{RunID: id, Status: o.Status, NativePhase: &o.Phase, Reason: o.Reason, Detail: o.Detail, Failure: o.Failure, Diagnostic: o.Diagnostic})
	}}
	observeBoundOnce(t, c, b.Workflow.Name)
	compositionOK(t, db.Close())
	reopened, err := store.Open(t.Context(), path, store.DefaultOptions(compositionClock))
	compositionOK(t, err)
	defer func() { compositionOK(t, reopened.Close()) }()
	r, err := reopened.Run(t.Context(), b.RunID)
	compositionOK(t, err)
	steps, err := reopened.Steps(t.Context(), b.RunID)
	compositionOK(t, err)
	if r.Status != stepmodel.RunFailed || r.DisplayReason != "volumes bound to different nodes" || len(steps) != 1 || steps[0].Status != stepmodel.StepFailed || !strings.Contains(r.Detail, "cache-volume") || r.Diagnostic == nil || len(r.Diagnostic.BoundVolumes) != 2 {
		t.Fatal("refusal not durable", r, steps)
	}
}
