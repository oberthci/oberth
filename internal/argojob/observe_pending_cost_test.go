//go:build observe_cost && observe_cost_s2

package argojob_test

import (
	"context"
	"runtime"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/store"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestObservePodGCBeforeWorkflowNodeSurvivesRestart(t *testing.T) {
	f := newNativeCostFixture(t, 1, 1)
	w, err := f.argo.ArgoprojV1alpha1().Workflows("ci").Get(t.Context(), f.names[0], meta.GetOptions{})
	compositionOK(t, err)
	empty := w.DeepCopy()
	empty.Status.Nodes = wf.Nodes{}
	_, err = f.argo.ArgoprojV1alpha1().Workflows("ci").Update(t.Context(), empty, meta.UpdateOptions{})
	compositionOK(t, err)
	ctx, cancel := context.WithCancel(t.Context())
	done, ready := make(chan struct{}), make(chan struct{})
	go func() { defer close(done); _ = f.hub.Run(ctx, func() { close(ready) }) }()
	defer func() { cancel(); <-done }()
	<-ready
	compositionOK(t, f.kube.CoreV1().Pods("ci").Delete(t.Context(), f.pods[0], meta.DeleteOptions{}))
	costUntil(t, func() bool { return len(f.hub.Pods(w.Name)) == 0 })
	runtime.GC() // No execution observer has consumed its queue.
	_, err = f.argo.ArgoprojV1alpha1().Workflows("ci").Update(t.Context(), w, meta.UpdateOptions{})
	compositionOK(t, err)
	observed := make(chan struct{})
	go func() { defer close(observed); _ = f.executor.Run(ctx) }()
	costUntil(t, func() bool {
		values, e := f.store.NativeTiming(ctx, f.ids[0], []string{"build"})
		v := values["build"]
		return e == nil && len(v.Attempts) > 0 && len(v.Attempts[0].Containers) > 0 && v.Attempts[0].Containers[0].Finished != nil
	})
	cancel()
	<-observed
	<-done
	compositionOK(t, f.store.Close())
	reopened, err := store.Open(t.Context(), f.path, store.DefaultOptions(compositionClock))
	compositionOK(t, err)
	defer func() { compositionOK(t, reopened.Close()) }()
	values, err := reopened.NativeTiming(t.Context(), f.ids[0], []string{"build"})
	compositionOK(t, err)
	a := values["build"].Attempts[0]
	if a.PodCreated == nil || a.Containers[0].Started == nil || a.Containers[0].Finished == nil || a.Containers[0].CommandFinished != nil {
		t.Fatal("restart lost GC milestones or inferred command evidence", a)
	}
}
