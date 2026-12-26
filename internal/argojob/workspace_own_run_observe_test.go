package argojob_test

import (
	"context"
	"strings"
	"testing"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/logcontract"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"github.com/oberthci/oberth/internal/store"
	core "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestPinnedExternalOccupancyObserverPersistsAndRecovers(t *testing.T) {
	for _, mode := range []string{"external", "own run", "missing status", "unknown finish", "released later", "released earlier"} {
		t.Run(mode, func(t *testing.T) {
			checkPinnedOccupancyObserver(t, mode)
		})
	}
}

func setPinnedPeer(c *argojob.Config, cache *boundVolumeCache, mode string) {
	if mode == "own run" {
		return
	}
	cache.PodObjects = cache.PodObjects[:1]
	if mode == "external" {
		return
	}
	cache.PodObjects[0].Status.Conditions[0].LastTransitionTime = meta.NewTime(time.Unix(100, 0))
	other := nativeWorkflow()
	other.Name, other.UID = "another-run", "another-uid"
	peer := nativePod(other, nativeNode("peer", ".peer", wf.NodeFailed, 1), 0)
	peer.Spec.NodeName = "small"
	peer.Spec.InitContainers = []core.Container{{Name: "init"}}
	peer.Spec.Containers = []core.Container{{Name: "main"}}
	peer.Status = core.PodStatus{Phase: core.PodFailed, InitContainerStatuses: []core.ContainerStatus{finishedPeerContainer("init", 99)}}
	switch mode {
	case "unknown finish":
		main := finishedPeerContainer("main", 99)
		main.State.Terminated.FinishedAt = meta.Time{}
		peer.Status.ContainerStatuses = []core.ContainerStatus{main}
	case "released earlier":
		peer.Status.ContainerStatuses = []core.ContainerStatus{finishedPeerContainer("main", 99)}
	case "released later":
		peer.Status.ContainerStatuses = []core.ContainerStatus{finishedPeerContainer("main", 101)}
	}
	c.Cache = &otherRunsVolumeCache{boundVolumeCache: cache, occupants: []*core.Pod{peer}}
}

func checkPinnedOccupancyObserver(t *testing.T, mode string) {
	t.Helper()
	p, _, native := fixture(t)
	db, path := compositionStorePath(t)
	registerCompositionRepository(t, db, p.View().Repository)
	request := requestForProgress()
	_, err := db.AcceptBatch(t.Context(), stateport.BatchAcceptance{ReceiveID: request.ReceiveID, Repository: request.Repo, Actor: request.Actor, Runs: []stateport.Acceptance{{Request: request, Prepared: p}}})
	compositionOK(t, err)
	c := argojob.Config{Workflows: native, Runs: db, Progress: db, Now: compositionClock}
	b, err := newTestExecutor(t, c).Create(t.Context(), p)
	compositionOK(t, err)
	cache := configureBoundObserver(t, &c, native, true)
	cache.nodes[0].Status.Allocatable = core.ResourceList{core.ResourceMemory: resource.MustParse("9606Mi")}
	pod := cache.PodObjects[0]
	pod.Spec.Containers[0].Resources.Requests = core.ResourceList{core.ResourceMemory: resource.MustParse("9280Mi")}
	pod.Status.Conditions[0].Message = "0/2 nodes are available: 1 Insufficient memory, 1 node(s) did not match PersistentVolume node affinity"
	setPinnedPeer(&c, cache, mode)
	wait := mode != "external" && mode != "released earlier"
	svc := conditionalService(t, db, db)
	reports := 0
	c.Reporter = &reportSpy{FinishedFunc: func(ctx context.Context, id string, o argojob.Observation) error {
		reports++
		return svc.Finished(ctx, service.FinishedRun{RunID: id, Status: o.Status, NativePhase: &o.Phase, Reason: o.Reason, Detail: o.Detail, Failure: o.Failure, Diagnostic: o.Diagnostic})
	}}
	// Failed shutdown leaves saved deciding facts for a fresh observer.
	c.Workflows = refusedBoundPatch{native}
	observeBoundOnce(t, c, b.Workflow.Name)
	if reports != 0 {
		t.Fatal("reported before shutdown", reports)
	}
	c.Workflows = native
	if !wait {
		cache.PodObjects, cache.nodes = nil, nil
	}
	observeBoundOnce(t, c, b.Workflow.Name)
	compositionOK(t, db.Close())
	reopened, err := store.Open(t.Context(), path, store.DefaultOptions(compositionClock))
	compositionOK(t, err)
	defer func() { compositionOK(t, reopened.Close()) }()
	run, err := reopened.Run(t.Context(), b.RunID)
	compositionOK(t, err)
	steps, err := reopened.Steps(t.Context(), b.RunID)
	compositionOK(t, err)
	if len(steps) != 1 {
		t.Fatal(steps)
	}
	if wait {
		if reports != 0 || run.Status == stepmodel.RunFailed || native.Object.Spec.Shutdown != "" || steps[0].Status != stepmodel.StepQueued || steps[0].Diagnostic.ResourceWait == nil {
			t.Fatal("stopped without proof of a release", reports, run, steps)
		}
		return
	}
	stoppedOnce := reports == 1 && native.Object.Spec.Shutdown == wf.ShutdownStrategyTerminate
	assertSavedExternalOccupancy(t, stoppedOnce, run, steps[0])
}

func assertSavedExternalOccupancy(t *testing.T, stoppedOnce bool, run stateport.Run, step stepmodel.RunStep) {
	t.Helper()

	log := service.NativeLogMeta(step, logcontract.Meta{})
	if !stoppedOnce || run.Status != stepmodel.RunFailed || step.Status != stepmodel.StepFailed || run.Failure == nil || run.Failure.Retry.Action != stepmodel.RetryNone {
		t.Fatal("external pin not terminal", stoppedOnce, run, step)
	}
	for _, detail := range []string{run.Detail, step.Detail, log.Detail} {
		if !strings.Contains(detail, "memory request 9280Mi of allocatable 9606Mi; other workloads hold the rest") {
			t.Fatal("lost saved diagnosis", detail)
		}
	}
}
