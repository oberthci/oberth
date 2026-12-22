package argojob_test

import (
	"context"
	"fmt"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"testing"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	argoutil "github.com/argoproj/argo-workflows/v4/workflow/util"
	"github.com/oberthci/oberth/internal/argojob"
	nativefake "github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestHoldGapWithoutAgentPickup(t *testing.T) {
	for _, mode := range []string{"observed", "terminal first", "terminal Pod cache gap"} {
		t.Run(mode, func(t *testing.T) { checkHoldGapWithoutPickup(t, mode) })
	}
}

func checkHoldGapWithoutPickup(t *testing.T, mode string) {
	t.Helper()
	p := defaultEvidenceAdmission(t)
	db := compositionStore(t)
	registerCompositionRepository(t, db, p.View().Repository)
	request := requestForProgress()
	request.Assist = new(true)
	_, err := db.AcceptBatch(t.Context(), stateport.BatchAcceptance{ReceiveID: request.ReceiveID, Repository: request.Repo, Actor: request.Actor, Runs: []stateport.Acceptance{{Request: request, Prepared: p}}})
	compositionOK(t, err)
	native := &nativefake.Workflows{}
	c := argojob.Config{Workflows: native, Runs: db, Progress: db, Now: compositionClock}
	_, err = newTestExecutor(t, c).Create(t.Context(), p)
	compositionOK(t, err)
	w := native.Object
	n := nativeNode(w.Name, "", wf.NodeFailed, compositionClock().Add(-time.Minute).Unix())
	n.Name = w.Name
	pod := nativePod(w, n, 7)
	h := model.LiveHold{HeldNotice: model.HeldNotice{RunID: p.View().RunID, NodeID: n.ID, PodUID: string(pod.UID), Generation: 1, HeldSince: compositionClock().Add(-time.Minute), SecondsAfterOpen: 1200}, PodName: pod.Name}
	cache := &nativefake.Cache{WorkflowObject: w, PodObjects: []*core.Pod{pod}}
	c.Cache, c.Pods = cache, &nativefake.Pods{Object: pod}
	if mode == "observed" {
		n.Phase, n.FinishedAt, w.Status.Phase = wf.NodeRunning, meta.Time{}, wf.WorkflowRunning
		pod.Status.ContainerStatuses[0].State = core.ContainerState{Running: &core.ContainerStateRunning{}}
		c.Pods.(*nativefake.Pods).ExecFunc = func(_ context.Context, q argojob.ExecRequest) error {
			_, err := fmt.Fprintf(q.Err, "oberth-hold: {\"t\":\"held\",\"generation\":1,\"heldSince\":%[1]q,\"offered_at\":%[1]q,\"ttl\":1200,\"remaining_ms\":60000}\n", h.HeldSince.Format(time.RFC3339))
			return err
		}
	} else {
		w.Status.Phase = wf.WorkflowFailed
		seedTerminalReceipt(t, &n, h, "expired")
		if mode == "terminal Pod cache gap" {
			cache.PodObjects = nil
		}
	}
	w.Status.Nodes = wf.Nodes{n.ID: n}
	svc := conditionalService(t, db, db)
	c.Reporter = &reportSpy{HoldResultFunc: svc.ObserveHold, HeldFunc: svc.Held, FinishedFunc: func(ctx context.Context, id string, o argojob.Observation) error {
		return svc.Finished(ctx, service.FinishedRun{RunID: id, Status: o.Status, NativePhase: &o.Phase, Reason: o.Reason, Detail: o.Detail, Failure: o.Failure, Diagnostic: o.Diagnostic})
	}}
	// A fresh executor has never observed the live hold or had an agent reader.
	e := newTestExecutor(t, c)
	compositionOK(t, e.RecoverChildrenForTest(t.Context()))
	e.ProcessForTest(t.Context(), w.Name)
	r, err := db.Run(t.Context(), h.RunID)
	compositionOK(t, err)
	if len(r.Assistance.Cycles) != 0 || r.Assistance.Count != 0 || r.Origin.Assisted {
		t.Fatal("passive offer changed assistance state", r.Assistance, r.Origin)
	}
	stats, err := db.AssistStats(t.Context(), stateport.AssistStatsFilter{Since: r.CreatedAt.Add(-time.Hour), Until: compositionClock().Add(time.Hour)})
	compositionOK(t, err)
	assertHoldGapCounts(t, r, stats.Totals, mode)
}

func assertHoldGapCounts(t *testing.T, r stateport.Run, counts model.AssistStatsCounts, mode string) {
	t.Helper()
	if counts.HoldsOffered != 1 || counts.FailedStepsWithoutRecordedHold != 0 || counts.ExecSessions != 0 || counts.Resumes != 0 {
		t.Fatal("real hold remained unrecorded or invented intervention", counts)
	}
	if mode != "observed" && (r.Status != stepmodel.RunFailed || counts.ExpiredHolds != 1) {
		t.Fatal("terminal first observation lost expiry or native result", r.Status, counts)
	}
}

type terminalLookupPods struct {
	*nativefake.Pods
	get func(string) (*core.Pod, error)
}

func (p terminalLookupPods) Get(_ context.Context, name string, _ meta.GetOptions) (*core.Pod, error) {
	return p.get(name)
}

func TestReviewTerminalFallbackRequestScaling(t *testing.T) {
	t.Parallel()
	for _, count := range []int{32, 256} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			t.Parallel()
			checkTerminalFallbackBound(t, count)
		})
	}
}

func checkTerminalFallbackBound(t *testing.T, count int) {
	t.Helper()
	f := liveResume(t)
	for i := 1; i < count; i++ {
		nativeHeldSibling(t, f, fmt.Sprintf("review-%d", i))
	}
	w := f.config.Workflows.(*nativefake.Workflows).Object
	names := map[string]string{}
	for id, n := range w.Status.Nodes {
		if n.Type != wf.NodeTypePod {
			continue
		}
		n.Phase = wf.NodeFailed
		w.Status.Nodes[id] = n
		names[argoutil.GeneratePodName(w.Name, n.Name, argoutil.GetTemplateFromNode(n), n.ID, argoutil.GetWorkflowPodNameVersion(w))] = n.ID
	}
	f.config.Cache.(*nativefake.Cache).PodObjects = nil
	checked := map[string]int{}
	gets := 0
	reports := map[string]int{}
	f.config.Pods = terminalLookupPods{Pods: f.pods, get: func(name string) (*core.Pod, error) {
		gets++
		checked[names[name]]++
		return nil, apierrors.NewNotFound(schema.GroupResource{Resource: "pods"}, name)
	}}
	f.config.Reporter.(*reportSpy).HoldResultFunc = func(_ context.Context, h model.LiveHold) error {
		reports[h.NodeID]++
		if h.State != "lost" || checked[h.NodeID] == 0 {
			t.Fatal("allowance exhaustion reported unchecked identity lost", h.NodeID)
		}
		return nil
	}
	now := f.config.Now()
	f.config.Now = func() time.Time { return now }
	e := newTestExecutor(t, f.config)
	compositionOK(t, e.RecoverChildrenForTest(t.Context()))
	// A fixed clock makes all checked identities ineligible for another lookup.
	for pass := 0; pass < (count+7)/8+3; pass++ {
		before := gets
		e.ProcessForTest(t.Context(), w.Name)
		t.Logf("nodes=%d pass=%d Pod API Gets=%d", count, pass+1, gets-before)
		if gets-before > 8 {
			t.Fatalf("per-pass bound exceeded: %d > 8", gets-before)
		}
	}
	if len(checked) != count || gets != count {
		t.Fatal("terminal lookups starved nodes or repeated before retry interval", len(checked), gets, count)
	}
	// Fulfilled attempts with an authoritative NotFound are final, even
	// after several retry intervals while sibling steps keep the run active.
	for range (count + 7) / 8 {
		now = now.Add(2 * time.Second)
		e.ProcessForTest(t.Context(), w.Name)
	}
	assertMissingHoldCounts(t, checked, reports)
}

func assertMissingHoldCounts(t *testing.T, checked, reports map[string]int) {
	t.Helper()
	for id, n := range checked {
		if n != 1 || reports[id] < 2 {
			t.Fatal("missing terminal identity was looked up again or not reconciled", id, n, reports[id])
		}
	}
}

func TestTerminalFallbackRetriesLateReceipt(t *testing.T) {
	f := liveResume(t)
	w := f.config.Workflows.(*nativefake.Workflows).Object
	n := w.Status.Nodes[f.request.Hold.NodeID]
	n.Phase = wf.NodeFailed
	w.Status.Nodes[n.ID] = n
	f.config.Cache.(*nativefake.Cache).PodObjects = nil
	now := f.config.Now()
	f.config.Now = func() time.Time { return now }
	gets, expired := 0, false
	f.config.Pods = terminalLookupPods{Pods: f.pods, get: func(name string) (*core.Pod, error) {
		gets++
		return f.pods.Object.DeepCopy(), nil
	}}
	f.config.Reporter.(*reportSpy).HoldResultFunc = func(_ context.Context, h model.LiveHold) error {
		expired = expired || h.Generation == 1 && h.State == "expired"
		return nil
	}
	e := newTestExecutor(t, f.config)
	compositionOK(t, e.RecoverChildrenForTest(t.Context()))
	e.ProcessForTest(t.Context(), w.Name)
	for range 3 {
		e.ProcessForTest(t.Context(), w.Name)
	}
	if gets != 1 || expired {
		t.Fatal("fallback retried before interval or invented expiry", gets, expired)
	}
	seedTerminalReceipt(t, &n, f.request.Hold, "expired")
	w.Status.Nodes[n.ID] = n
	now = now.Add(2 * time.Second)
	e.ProcessForTest(t.Context(), w.Name)
	if gets != 2 || !expired {
		t.Fatal("late Pod/receipt was never retried", gets, expired)
	}
}

func TestTerminalFallbackExhaustionDefersFinish(t *testing.T) {
	f := liveResume(t)
	now := f.config.Now()
	f.config.Now = func() time.Time { return now }
	for i := 1; i < 16; i++ {
		nativeHeldSibling(t, f, fmt.Sprintf("pending-%d", i))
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
	gets, finished := 0, 0
	f.config.Pods = terminalLookupPods{Pods: f.pods, get: func(name string) (*core.Pod, error) {
		gets++
		return nil, apierrors.NewNotFound(schema.GroupResource{Resource: "pods"}, name)
	}}
	spy := f.config.Reporter.(*reportSpy)
	spy.HoldResultFunc = func(context.Context, model.LiveHold) error { return nil }
	spy.FinishedFunc = func(context.Context, string, argojob.Observation) error { finished++; return nil }
	e := newTestExecutor(t, f.config)
	compositionOK(t, e.RecoverChildrenForTest(t.Context()))
	e.ProcessForTest(t.Context(), w.Name)
	if gets != 8 || finished != 0 {
		t.Fatal("pending terminal identities allowed finalization", gets, finished)
	}
	now = now.Add(2 * time.Second)
	e.ProcessForTest(t.Context(), w.Name)
	if gets != 16 || finished != 1 {
		t.Fatal("checked terminal identities did not finish", gets, finished)
	}
}

func TestMissingFulfilledHoldRetriesReportWithoutLookup(t *testing.T) {
	f := liveResume(t)
	w := f.config.Workflows.(*nativefake.Workflows).Object
	n := w.Status.Nodes[f.request.Hold.NodeID]
	n.Phase = wf.NodeFailed
	w.Status.Nodes[n.ID] = n
	f.config.Cache.(*nativefake.Cache).PodObjects = nil
	now := f.config.Now()
	f.config.Now = func() time.Time { return now }
	gets, reports := 0, 0
	f.config.Pods = terminalLookupPods{Pods: f.pods, get: func(name string) (*core.Pod, error) {
		gets++
		return nil, apierrors.NewNotFound(schema.GroupResource{Resource: "pods"}, name)
	}}
	f.config.Reporter.(*reportSpy).HoldResultFunc = func(_ context.Context, h model.LiveHold) error {
		reports++
		if h.State != "lost" {
			t.Fatal("missing fulfilled hold not reported lost", h)
		}
		if reports == 1 {
			return fmt.Errorf("report temporarily unavailable")
		}
		return nil
	}
	e := newTestExecutor(t, f.config)
	compositionOK(t, e.RecoverChildrenForTest(t.Context()))
	for range 6 {
		e.ProcessForTest(t.Context(), w.Name)
		now = now.Add(3 * time.Second)
	}
	if gets != 1 || reports != 6 {
		t.Fatal("missing Pod was polled or loss reconciliation stopped", gets, reports)
	}
}

func TestMissingFulfilledHoldFinalityBoundary(t *testing.T) {
	for _, change := range []string{"new StartedAt", "untrack and recover", "retire and recover", "same attempt Pod reappears"} {
		t.Run(change, func(t *testing.T) {
			checkMissingFulfilledHoldFinality(t, change)
		})
	}
}

func checkMissingFulfilledHoldFinality(t *testing.T, change string) {
	t.Helper()
	f := liveResume(t)
	w := f.config.Workflows.(*nativefake.Workflows).Object
	n := w.Status.Nodes[f.request.Hold.NodeID]
	n.Phase = wf.NodeFailed
	w.Status.Nodes[n.ID] = n
	cache := f.config.Cache.(*nativefake.Cache)
	cache.PodObjects = nil
	now := f.config.Now()
	f.config.Now = func() time.Time { return now }
	gets, reports := 0, 0
	f.config.Pods = terminalLookupPods{Pods: f.pods, get: func(name string) (*core.Pod, error) {
		gets++
		return nil, apierrors.NewNotFound(schema.GroupResource{Resource: "pods"}, name)
	}}
	f.config.Reporter.(*reportSpy).HoldResultFunc = func(_ context.Context, h model.LiveHold) error {
		reports++
		if h.State != "lost" {
			t.Fatal("unexpected terminal report", h)
		}
		return nil
	}
	e := newTestExecutor(t, f.config)
	compositionOK(t, e.RecoverChildrenForTest(t.Context()))
	e.ProcessForTest(t.Context(), w.Name)
	if gets != 1 || reports != 1 {
		t.Fatal("fixture did not remember absence", gets, reports)
	}
	now = now.Add(3 * time.Second)
	want := 2
	switch change {
	case "new StartedAt":
		n.StartedAt = meta.NewTime(n.StartedAt.Add(time.Second))
		w.Status.Nodes[n.ID] = n
	case "untrack and recover":
		e.Untrack(w.Name)
		if e.TrackingForTest(w.Name) {
			t.Fatal("tracking survived untrack")
		}
		compositionOK(t, e.RecoverChildrenForTest(t.Context()))
	case "retire and recover":
		retireMissingHold(t, e, w, &now)
		compositionOK(t, e.RecoverChildrenForTest(t.Context()))
	case "same attempt Pod reappears":
		// Lost is final for node ID + StartedAt, even if a same-key Pod
		// later reaches the cache. It does not promise receipt resurrection.
		pod := f.pods.Object.DeepCopy()
		pod.UID = "reappeared"
		pod.Status.ContainerStatuses = nil
		cache.PodObjects = []*core.Pod{pod}
		want = 1
	}
	priorReports := reports
	for range 3 {
		e.ProcessForTest(t.Context(), w.Name)
		now = now.Add(3 * time.Second)
	}
	if gets != want || reports != priorReports+3 {
		t.Fatal("absence escaped its attempt/tracking lifetime", gets, reports, want)
	}
}

func retireMissingHold(t *testing.T, e *argojob.Executor, w *wf.Workflow, now *time.Time) {
	t.Helper()
	w.Status.Phase = wf.WorkflowFailed
	e.ProcessForTest(t.Context(), w.Name)
	*now = now.Add(2 * time.Minute)
	e.ProcessForTest(t.Context(), w.Name)
	if e.TrackingForTest(w.Name) {
		t.Fatal("completed tracking did not retire")
	}
	// The fake reporter leaves the stored run Running, so recovery can bind
	// the same completed native attempt again with a fresh tracking lifetime.
	w.Status.Phase = wf.WorkflowRunning
}
