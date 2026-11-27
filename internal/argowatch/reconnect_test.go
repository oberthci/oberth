package argowatch_test

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/argowatch"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/watch"
)

type reconnectClient struct {
	lists   atomic.Int32
	streams chan *watch.RaceFreeFakeWatcher
}

func (c *reconnectClient) List(context.Context, meta.ListOptions) (*wf.WorkflowList, error) {
	c.lists.Add(1)
	return &wf.WorkflowList{ListMeta: meta.ListMeta{ResourceVersion: "1"}}, nil
}

func (c *reconnectClient) Watch(_ context.Context, o meta.ListOptions) (watch.Interface, error) {
	if o.SendInitialEvents != nil && *o.SendInitialEvents {
		return nil, apierrors.NewBadRequest("streaming list unsupported")
	}
	w := watch.NewRaceFreeFake()
	c.streams <- w
	return w, nil
}

func TestNormalWatchReconnectRecoversHealth(t *testing.T) {
	c := &reconnectClient{streams: make(chan *watch.RaceFreeFakeWatcher, 4)}
	pods := podLists{watchCalls: newWatchCalls()}
	h, ctx, changes := startWatchHub(t, argowatch.Config{Now: func() time.Time { return time.Date(2026, 11, 27, 0, 0, 0, 0, time.UTC) }, Namespace: "ci", Workflows: c, Pods: pods})
	first := <-c.streams
	w := &wf.Workflow{ObjectMeta: meta.ObjectMeta{Name: "own", Namespace: "ci", ResourceVersion: "2", UID: "own", Labels: map[string]string{"oberth.ci/engine": "argo"}}}
	first.Add(w)
	_ = changedName(t, ctx, changes)
	first.Stop() // At least one event avoids client-go's short-empty-watch relist.
	var second *watch.RaceFreeFakeWatcher
	select {
	case second = <-c.streams:
	case <-ctx.Done():
		t.Fatal("watch did not reconnect")
	}
	w = w.DeepCopy()
	w.ResourceVersion = "3"
	w.Status.Phase = wf.WorkflowRunning
	second.Modify(w)
	for {
		_ = changedName(t, ctx, changes)
		if got, ok := h.Workflow("own"); ok && got.ResourceVersion == "3" {
			break
		}
	}
	if c.lists.Load() < 2 {
		t.Fatal("reconnect did not synchronize unchanged objects")
	}
	if !h.Healthy() {
		t.Fatalf("resumed watch delivered RV3 but remains unhealthy; list calls=%d", c.lists.Load())
	}
}
