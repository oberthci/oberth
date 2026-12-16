package argojob_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	argoutil "github.com/argoproj/argo-workflows/v4/workflow/util"
	"github.com/oberthci/oberth/internal/argojob"
	nativefake "github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/model"
	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

func TestReview2PendingLookupsSurviveReportBackoff(t *testing.T) {
	t.Parallel()
	checkPendingReportBackoff(t, false)
}

func TestHoldReportPendingLookupsSurviveReceiptBackoff(t *testing.T) {
	t.Parallel()
	checkPendingReportBackoff(t, true)
}

func checkPendingReportBackoff(t *testing.T, receiptError bool) {
	t.Helper()
	const count = 64
	f, w := terminalBacklog(t, count, "backoff")
	now := f.config.Now()
	f.config.Now = func() time.Time { return now }
	checked := map[string]bool{}
	broken := ""
	f.config.Pods = terminalLookupPods{Pods: f.pods, get: func(name string) (*core.Pod, error) {
		if broken == "" {
			broken = name
		}
		checked[name] = true
		if name == broken && !receiptError {
			return nil, fmt.Errorf("one Pod lookup unavailable")
		}
		return nil, apierrors.NewNotFound(schema.GroupResource{Resource: "pods"}, name)
	}}
	finished := 0
	spy := f.config.Reporter.(*reportSpy)
	spy.HoldResultFunc = func(context.Context, model.LiveHold) error {
		if receiptError {
			return fmt.Errorf("receipt store unavailable")
		}
		return nil
	}
	spy.FinishedFunc = func(context.Context, string, argojob.Observation) error {
		finished++
		if len(checked) < count {
			t.Errorf("published final verdict with only %d/%d terminal identities checked", len(checked), count)
		}
		return nil
	}
	e := newTestExecutor(t, f.config)
	compositionOK(t, e.RecoverChildrenForTest(t.Context()))
	start := now
	for _, at := range []time.Duration{0, time.Second, 3 * time.Second, 7 * time.Second, 15 * time.Second, 15*time.Second + time.Millisecond} {
		now = start.Add(at)
		e.ProcessForTest(t.Context(), w.Name)
		t.Logf("at=%s checked=%d finished=%d", at, len(checked), finished)
	}
	if finished != 0 {
		t.Fatal("cooldown finalized pending initial work", finished)
	}
	for _, at := range []time.Duration{23 * time.Second, 31 * time.Second, 39 * time.Second} {
		now = start.Add(at)
		e.ProcessForTest(t.Context(), w.Name)
	}
	if len(checked) != count || finished != 1 {
		t.Fatal("initial backlog or bounded error completion lost", len(checked), finished)
	}
}

func TestReview2BackoffRetiresBeforeReachableReceipt(t *testing.T) {
	t.Parallel()
	const count = 128
	f, w := terminalBacklog(t, count, "retire")
	now := f.config.Now()
	f.config.Now = func() time.Time { return now }
	names, lastID := terminalPodNames(w)
	last := w.Status.Nodes[lastID]
	pod := nativePod(w, last, 7)
	seedTerminalReceipt(t, &last, model.LiveHold{HeldNotice: model.HeldNotice{PodUID: string(pod.UID), Generation: 1}}, "expired")
	w.Status.Nodes[lastID] = last
	w.Status.Phase = wf.WorkflowFailed
	f.config.Cache.(*nativefake.Cache).PodObjects = nil
	checked := map[string]bool{}
	broken := ""
	f.config.Pods = terminalLookupPods{Pods: f.pods, get: func(name string) (*core.Pod, error) {
		if broken == "" {
			broken = name
		}
		checked[name] = true
		if name == broken {
			return nil, fmt.Errorf("one Pod lookup unavailable")
		}
		if names[name].ID == lastID {
			return pod.DeepCopy(), nil
		}
		return nil, apierrors.NewNotFound(schema.GroupResource{Resource: "pods"}, name)
	}}
	expired, finished := 0, 0
	spy := f.config.Reporter.(*reportSpy)
	spy.HoldResultFunc = func(_ context.Context, h model.LiveHold) error {
		if h.NodeID == lastID && h.Generation == 1 && h.State == "expired" {
			expired++
		}
		return nil
	}
	spy.FinishedFunc = func(context.Context, string, argojob.Observation) error { finished++; return nil }
	e := newTestExecutor(t, f.config)
	compositionOK(t, e.RecoverChildrenForTest(t.Context()))
	start := now
	for _, at := range []time.Duration{0, time.Second, 3 * time.Second, 7 * time.Second, 15 * time.Second, 15*time.Second + time.Millisecond, 23 * time.Second, 31 * time.Second, 39 * time.Second, 47 * time.Second, 55 * time.Second, 63 * time.Second, 71 * time.Second, 75*time.Second + time.Millisecond, 79 * time.Second, 87 * time.Second, 95 * time.Second, 103 * time.Second} {
		now = start.Add(at)
		e.ProcessForTest(t.Context(), w.Name)
		t.Logf("at=%s checked=%d finished=%d expired=%d tracking=%t", at, len(checked), finished, expired, e.TrackingForTest(w.Name))
	}
	if expired == 0 {
		t.Fatalf("retired after checking %d/%d nodes without fetching available valid expiry receipt on %s", len(checked), count, lastID)
	}
	if len(checked) != count || finished != 1 {
		t.Fatal("terminal scan did not reach all identities and finish", len(checked), finished)
	}
}

func TestHoldReportPendingLookupsSurviveHydrationFailure(t *testing.T) {
	for _, beforeScan := range []bool{false, true} {
		t.Run(fmt.Sprintf("beforeScan=%t", beforeScan), func(t *testing.T) {
			checkPendingHydrationFailure(t, beforeScan)
		})
	}
}

func checkPendingHydrationFailure(t *testing.T, beforeScan bool) {
	t.Helper()
	const count = 16
	f, w := terminalBacklog(t, count, "hydrate")
	now, start := f.config.Now(), f.config.Now()
	f.config.Now = func() time.Time { return now }
	checked, gets, finished, reads := map[string]bool{}, 0, 0, 0
	lookup := failingTerminalLookup(checked)
	f.config.Pods = terminalLookupPods{Pods: f.pods, get: func(name string) (*core.Pod, error) {
		gets++
		return lookup(name)
	}}
	nodes, failing := w.Status.Nodes, true
	f.config.OffloadedNodes = offloadedHoldNodes(func(context.Context, string, string) (wf.Nodes, error) {
		reads++
		if !failing {
			return nodes, nil
		}
		return nil, fmt.Errorf("offload storage unavailable")
	})
	spy := f.config.Reporter.(*reportSpy)
	spy.HoldResultFunc = func(context.Context, model.LiveHold) error { return nil }
	spy.FinishedFunc = func(context.Context, string, argojob.Observation) error {
		finished++
		if len(checked) != count {
			t.Fatal("hydrated graph finalized before initial scan", len(checked), count)
		}
		return nil
	}
	e := newTestExecutor(t, f.config)
	compositionOK(t, e.RecoverChildrenForTest(t.Context()))
	if !beforeScan {
		e.ProcessForTest(t.Context(), w.Name)
	}
	w.Status.OffloadNodeStatusVersion = "unavailable"
	f.config.Cache.(*nativefake.Cache).PodObjects = []*core.Pod{f.pods.Object}
	e.ProcessForTest(t.Context(), w.Name)
	// A later offloaded observation has no graph from which to rebuild pending work.
	w.Status.Nodes = nil
	f.config.Cache.(*nativefake.Cache).PodObjects = nil
	for _, at := range []time.Duration{14 * time.Second, 14*time.Second + time.Millisecond} {
		now = start.Add(at)
		e.ProcessForTest(t.Context(), w.Name)
		if finished != 0 || !e.TrackingForTest(w.Name) {
			t.Fatal("hydration error or cooldown skipped pending initial lookups", finished, len(checked))
		}
	}
	if reads < 3 {
		t.Fatal("hydration failure shortcuts were not exercised", reads)
	}
	failing = false
	f.config.Cache.(*nativefake.Cache).PodObjects = nil
	for _, at := range []time.Duration{16 * time.Second, 24 * time.Second} {
		now = start.Add(at)
		before := gets
		e.ProcessForTest(t.Context(), w.Name)
		if gets-before > 8 {
			t.Fatal("hydration recovery exceeded lookup allowance", gets-before)
		}
	}
	if len(checked) != count || finished != 1 {
		t.Fatal("attempted lookups did not retain bounded error completion", len(checked), finished)
	}
	checkOffloadSnapshot(t, w, "unavailable")
}

func checkOffloadSnapshot(t *testing.T, w *wf.Workflow, version string) {
	t.Helper()
	if len(w.Status.Nodes) != 0 || w.Status.OffloadNodeStatusVersion != version {
		t.Fatal("hold hydration mutated the observed Workflow", w.Status)
	}
}

func terminalBacklog(t *testing.T, count int, prefix string) (*liveResumeFixture, *wf.Workflow) {
	t.Helper()
	f := liveResume(t)
	for i := 1; i < count; i++ {
		nativeHeldSibling(t, f, fmt.Sprintf("%s-%03d", prefix, i))
	}
	w := f.config.Workflows.(*nativefake.Workflows).Object
	for id, n := range w.Status.Nodes {
		if n.Type == wf.NodeTypePod {
			n.Phase = wf.NodeFailed
			w.Status.Nodes[id] = n
		}
	}
	w.Status.Phase = wf.WorkflowFailed
	f.config.Cache.(*nativefake.Cache).PodObjects = nil
	return f, w
}

func terminalPodNames(w *wf.Workflow) (map[string]wf.NodeStatus, string) {
	names, lastID := map[string]wf.NodeStatus{}, ""
	for id, n := range w.Status.Nodes {
		if n.Type != wf.NodeTypePod {
			continue
		}
		if id > lastID {
			lastID = id
		}
		name := argoutil.GeneratePodName(w.Name, n.Name, argoutil.GetTemplateFromNode(n), n.ID, argoutil.GetWorkflowPodNameVersion(w))
		names[name] = n
	}
	return names, lastID
}

func failingTerminalLookup(checked map[string]bool) func(string) (*core.Pod, error) {
	broken := ""
	return func(name string) (*core.Pod, error) {
		checked[name] = true
		if broken == "" {
			broken = name
		}
		if name == broken {
			return nil, fmt.Errorf("one Pod lookup unavailable")
		}
		return nil, apierrors.NewNotFound(schema.GroupResource{Resource: "pods"}, name)
	}
}
