package argojob_test

import (
	"context"
	"strings"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/logcontract"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"github.com/oberthci/oberth/internal/store"
	core "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
)

func TestPinnedExternalOccupancyObserverPersistsAndRecovers(t *testing.T) {
	for _, own := range []bool{false, true} {
		t.Run(map[bool]string{false: "external", true: "own run"}[own], func(t *testing.T) {
			checkPinnedOccupancyObserver(t, own)
		})
	}
}

func checkPinnedOccupancyObserver(t *testing.T, own bool) {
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
	if !own {
		cache.PodObjects = cache.PodObjects[:1]
	}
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
	if !own {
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
	if own {
		if reports != 0 || native.Object.Spec.Shutdown != "" || steps[0].Status != stepmodel.StepQueued || steps[0].Diagnostic.ResourceWait == nil {
			t.Fatal("own run stopped", reports, run, steps)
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
