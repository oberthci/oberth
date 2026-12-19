package argojob_test

import (
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/argoproj/argo-workflows/v4/util/logging"
	"github.com/argoproj/argo-workflows/v4/util/telemetry"
	"github.com/argoproj/argo-workflows/v4/workflow/gccontroller"
	"github.com/argoproj/argo-workflows/v4/workflow/metrics"
	argoutil "github.com/argoproj/argo-workflows/v4/workflow/util"
	"github.com/oberthci/oberth/internal/argojob"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/watch"
	"k8s.io/client-go/tools/cache"
)

func exerciseCancelledTTLUpdate(t *testing.T, before, after *wf.Workflow, pod *core.Pod) {
	t.Helper()
	// The pinned controller uses real time; bound actual informer/HTTP I/O, not
	// a logical-time assertion. Initial completed state retains its full day.
	ctx, cancel := argojob.CollectionContext(t)
	defer cancel()
	ctx = logging.TestContext(ctx)
	before = before.DeepCopy()
	after = after.DeepCopy()
	before.Labels["workflows.argoproj.io/completed"] = "true"
	after.Labels["workflows.argoproj.io/completed"] = "true"
	after.ResourceVersion = "2" // API-assigned version after the release patch.
	initial, err := argoutil.ToUnstructured(before)
	compositionOK(t, err)
	updated, err := argoutil.ToUnstructured(after)
	compositionOK(t, err)
	events := watch.NewRaceFreeFake()
	defer events.Stop()
	informer := cache.NewSharedIndexInformer(noWatchList{&cache.ListWatch{ListFunc: func(meta.ListOptions) (runtime.Object, error) {
		return &unstructured.UnstructuredList{Items: []unstructured.Unstructured{*initial}}, nil
	}, WatchFunc: func(meta.ListOptions) (watch.Interface, error) { return events, nil }}}, &unstructured.Unstructured{}, 0, cache.Indexers{})
	client, deleted := nativeCollectionClient(t, ctx, after, pod)
	m, err := metrics.New(ctx, telemetry.TestScopeName, telemetry.TestScopeName, &telemetry.Config{}, metrics.Callbacks{})
	compositionOK(t, err)
	controller := gccontroller.NewController(ctx, client, informer, m, nil)
	done := make(chan error, 1)
	go func() { done <- controller.Run(ctx, 1) }()
	if !cache.WaitForCacheSync(ctx.Done(), informer.HasSynced) {
		cancel()
		<-done
		t.Fatal("TTL informer failed to load initial completed Workflow")
	}
	start := meta.Now()
	events.Modify(updated)
	select {
	case <-deleted:
		t.Log("native TTL update-to-DELETE", meta.Now().Sub(start.Time))
	case <-ctx.Done():
		t.Error("native TTL update did not collect the cancelled Workflow")
	}
	cancel()
	compositionOK(t, <-done)
}

func TestCancelledTTLControllerUpdateOfRecentCompletion(t *testing.T) {
	_, f, _, pod := collectionFixture(t)
	before := f.Object.DeepCopy()
	before.DeletionTimestamp = nil
	before.Status.Phase = wf.WorkflowFailed
	before.Status.FinishedAt = meta.Now()
	after := before.DeepCopy()
	after.Finalizers = nil
	after.Spec.TTLStrategy = &wf.TTLStrategy{SecondsAfterCompletion: new(int32(0))}
	exerciseCancelledTTLUpdate(t, before, after, pod)
}
