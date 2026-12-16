package argojob_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/argojob"
	nativefake "github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/model"
	core "k8s.io/api/core/v1"
)

func TestHoldOffloadHydratedBacklogSurvivesReceiptCooldown(t *testing.T) {
	f, w := terminalBacklog(t, 16, "hydrated-backlog")
	nodes := w.Status.Nodes.DeepCopy()
	for id, n := range w.Status.Nodes {
		n.Phase = wf.NodeRunning
		w.Status.Nodes[id] = n
	}
	w.Status.Phase = wf.WorkflowRunning
	cache := f.config.Cache.(*nativefake.Cache)
	cache.PodObjects = []*core.Pod{f.pods.Object}
	now, start := f.config.Now(), f.config.Now()
	f.config.Now = func() time.Time { return now }
	checked := map[string]bool{}
	f.config.Pods = terminalLookupPods{Pods: f.pods, get: failingTerminalLookup(checked)}
	f.config.OffloadedNodes = offloadedHoldNodes(func(context.Context, string, string) (wf.Nodes, error) { return nodes, nil })
	finished := 0
	spy := f.config.Reporter.(*reportSpy)
	spy.HoldResultFunc = func(context.Context, model.LiveHold) error { return fmt.Errorf("receipt store unavailable") }
	spy.FinishedFunc = func(context.Context, string, argojob.Observation) error {
		finished++
		if len(checked) != 16 {
			t.Fatal("hydrated graph bypassed initial readiness during cooldown", len(checked))
		}
		return nil
	}
	e := newTestExecutor(t, f.config)
	compositionOK(t, e.RecoverChildrenForTest(t.Context()))
	for _, at := range []time.Duration{0, time.Second, 3 * time.Second, 7 * time.Second, 15 * time.Second} {
		now = start.Add(at)
		e.ProcessForTest(t.Context(), w.Name)
	}
	if len(checked) != 0 || finished != 0 {
		t.Fatal("live fixture already scanned terminal work", len(checked), finished)
	}
	w.Status.Nodes = nil
	w.Status.Phase, w.Status.OffloadNodeStatusVersion = wf.WorkflowFailed, "available"
	// A held Pod triggers hydration but cannot satisfy an owned identity lookup.
	foreign := f.pods.Object.DeepCopy()
	foreign.OwnerReferences = nil
	cache.PodObjects = []*core.Pod{foreign}
	now = start.Add(15*time.Second + time.Millisecond)
	e.ProcessForTest(t.Context(), w.Name)
	if finished != 0 {
		t.Fatal("hydration cooldown finalized unchecked work", finished)
	}
	cache.PodObjects = nil
	for _, at := range []time.Duration{23 * time.Second, 31 * time.Second} {
		now = start.Add(at)
		e.ProcessForTest(t.Context(), w.Name)
	}
	if len(checked) != 16 || finished != 1 {
		t.Fatal("hydrated initial backlog lost after cached Pod disappeared", len(checked), finished)
	}
	checkOffloadSnapshot(t, w, "available")
}
