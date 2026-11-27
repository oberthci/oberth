//go:build observe_cost && observe_cost_s2

package argojob_test

import (
	"context"
	"sync"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"k8s.io/apimachinery/pkg/watch"
	ktest "k8s.io/client-go/testing"
)

func TestObserveInformerGapSurvivesPausedQueue(t *testing.T) {
	f := newNativeCostFixture(t, 1, 1)
	var mu sync.Mutex
	var watches []watch.Interface
	f.argo.PrependWatchReactor("workflows", func(action ktest.Action) (bool, watch.Interface, error) {
		if handled, result, err := costNoWatchList(action); handled {
			return handled, result, err
		}
		result, err := f.argo.Tracker().Watch(wf.SchemeGroupVersion.WithResource("workflows"), "ci")
		mu.Lock()
		watches = append(watches, result)
		mu.Unlock()
		return true, result, err
	})
	ctx, cancel := context.WithCancel(t.Context())
	done, ready := make(chan struct{}), make(chan struct{})
	go func() { defer close(done); _ = f.hub.Run(ctx, func() { close(ready) }) }()
	defer func() { cancel(); <-done }()
	<-ready
	mu.Lock()
	first := watches[0]
	mu.Unlock()
	// Execution observation is still paused. Break the actual informer watch;
	// its relist contains the exact same native facts and resource versions.
	first.Stop()
	costUntil(t, func() bool {
		mu.Lock()
		count := len(watches)
		mu.Unlock()
		return count >= 2 && f.hub.Healthy()
	})
	observed := make(chan struct{})
	go func() { defer close(observed); _ = f.executor.Run(ctx) }()
	defer func() { cancel(); <-observed }()
	costUntil(t, func() bool {
		value, err := f.store.WorkflowTiming(ctx, f.ids[0])
		if err != nil {
			return false
		}
		for _, gap := range value.Gaps {
			if gap.Source == "workflow" {
				return true
			}
		}
		return false
	})
}
