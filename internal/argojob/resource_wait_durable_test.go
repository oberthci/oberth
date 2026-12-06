package argojob_test

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/argowatch"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"github.com/oberthci/oberth/internal/store"
	core "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

type waitCapacityCache struct {
	*fake.Cache
	capacity core.ResourceList
}

func (c waitCapacityCache) ResourceSnapshot() argowatch.ResourceCapacity {
	return argowatch.ResourceCapacity{Largest: c.capacity.DeepCopy()}
}

type waitProgress struct {
	*store.Store
	cancel context.CancelFunc
}

func (p waitProgress) SaveProgress(ctx context.Context, id string, value stateport.Progress) error {
	err := p.Store.SaveProgress(ctx, id, value)
	p.cancel()
	return err
}

func TestResourceWaitObserverRetainsFactsAcrossStoreReopen(t *testing.T) {
	for _, kind := range []core.ResourceName{core.ResourceCPU, core.ResourceMemory} {
		t.Run(string(kind), func(t *testing.T) { checkResourceWaitReopen(t, kind) })
	}
}

func checkResourceWaitReopen(t *testing.T, kind core.ResourceName) {
	t.Helper()
	p, _, native := fixture(t)
	s, path := compositionStorePath(t)
	registerCompositionRepository(t, s, "forge/org/repo")
	request := requestForProgress()
	_, err := s.AcceptBatch(t.Context(), stateport.BatchAcceptance{ReceiveID: request.ReceiveID, Repository: request.Repo, Actor: request.Actor, Runs: []stateport.Acceptance{{Request: request, Prepared: p}}})
	compositionOK(t, err)
	_, err = argojob.New(argojob.Config{Workflows: native, Runs: s}).Create(t.Context(), p)
	compositionOK(t, err)
	w := native.Object
	n := nativeNode("pending", "", wf.NodePending, 1)
	n.Name = w.Name
	w.Status.Phase, w.Status.Nodes = wf.WorkflowRunning, wf.Nodes{n.ID: n}
	pod := nativePod(w, n, 0)
	pod.CreationTimestamp = meta.NewTime(compositionClock().Add(-3 * time.Hour))
	pod.Status = core.PodStatus{Phase: core.PodPending, Conditions: []core.PodCondition{{Type: core.PodScheduled, Status: core.ConditionFalse, Reason: "Unschedulable", Message: "0/1 nodes are available: 1 Insufficient " + string(kind) + "."}}}
	pod.Spec.Containers[0].Resources.Requests = core.ResourceList{core.ResourceCPU: resource.MustParse("3900m"), core.ResourceMemory: resource.MustParse("4Gi")}
	cache := waitCapacityCache{Cache: &fake.Cache{WorkflowObject: w, PodObjects: []*core.Pod{pod}}, capacity: core.ResourceList{core.ResourceCPU: resource.MustParse("10.5"), core.ResourceMemory: resource.MustParse("16Gi")}}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	c := argojob.Config{Workflows: native, Runs: s, Progress: waitProgress{Store: s, cancel: cancel}, Cache: cache, Now: compositionClock}
	if err := argojob.New(c).Run(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal("observer did not persist its wait", err)
	}
	compositionOK(t, s.Close())
	reopened, err := store.Open(t.Context(), path, store.DefaultOptions(compositionClock))
	compositionOK(t, err)
	defer func() { compositionOK(t, reopened.Close()) }()
	run, err := reopened.Run(t.Context(), p.View().RunID)
	compositionOK(t, err)
	steps, err := reopened.Steps(t.Context(), run.ID)
	compositionOK(t, err)
	wantRequest, wantCapacity := int64(3900), int64(10500)
	if kind == core.ResourceMemory {
		wantRequest, wantCapacity = 4<<30, 16<<30
	}
	if run.Diagnostic == nil || len(steps) != 1 || steps[0].Diagnostic == nil {
		t.Fatal("retained wait diagnosis missing", run, steps)
	}
	want := &stepmodel.ResourceWaitFact{Since: pod.CreationTimestamp.Time, Resource: string(kind), Request: wantRequest, Allocatable: wantCapacity}
	if !reflect.DeepEqual(run.Diagnostic.ResourceWait, want) || !reflect.DeepEqual(steps[0].Diagnostic.ResourceWait, want) {
		t.Fatal("native cache/store lost Pod wait facts", run.Diagnostic, steps[0].Diagnostic)
	}
}
