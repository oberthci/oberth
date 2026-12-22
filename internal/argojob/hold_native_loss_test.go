package argojob_test

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/argojob"
	nativefake "github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/store"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestNativeHoldLoss(t *testing.T) {
	for _, tc := range []struct {
		name, cause     string
		restart, pickup bool
	}{
		{"oom", "hold lost: out of memory", false, true},
		{"oom with opening receipt", "hold lost: out of memory", false, true},
		{"deleted after restart", "hold lost: pod gone", true, true},
		{"deleted before Argo", "hold lost: pod gone", false, true},
		{"evicted before pickup", "hold lost: pod evicted", false, false},
		{"node gone", "hold lost: node gone", true, true},
		{"drained after a signal", "hold lost: node gone", false, true},
		{"deleted after a signal", "hold lost: pod gone", false, true},
		{"deleting after a signal", "hold lost: pod gone", false, true},
		{"evicted after a signal", "hold lost: pod evicted", false, true},
		{"killed with opening receipt", "hold lost: container killed", false, true},
		{"slow", "", false, true},
		{"slow Pod read", "", false, true},
		{"exit 137 without a signal", "", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := openNativeLossFixture(t, tc.pickup)
			f.end(t, tc.name)
			svc := f.service(t)
			if tc.restart {
				compositionOK(t, f.db.Close())
				db, err := store.Open(t.Context(), f.path, store.DefaultOptions(compositionClock))
				compositionOK(t, err)
				f.db, f.config.Runs, f.config.Progress = db, db, db
				svc = f.service(t)
				f.observer = f.recover(t, svc)
			}
			if tc.name == "oom" {
				other := f.recover(t, f.service(t))
				var both sync.WaitGroup
				for _, e := range []*argojob.Executor{f.observer, other} {
					both.Go(func() { e.ProcessForTest(t.Context(), f.workflow.Name) })
				}
				both.Wait()
			} else {
				f.observer.ProcessForTest(t.Context(), f.workflow.Name)
			}
			f.assertViews(t, svc, tc.cause, tc.pickup)
			if tc.name == "oom with opening receipt" {
				f.assertAuthoredExit(t)
			}
		})
	}
}

type nativeLossFixture struct {
	config   argojob.Config
	db       *store.Store
	path     string
	workflow *wf.Workflow
	pod      *core.Pod
	observer *argojob.Executor
	id       string
	now      time.Time
}

func openNativeLossFixture(t *testing.T, pickup bool) *nativeLossFixture {
	t.Helper()
	p, request := defaultEvidenceAdmissionForRun(t, strings.Repeat("a", 32)), requestForProgress()
	f := &nativeLossFixture{id: p.View().RunID, now: compositionClock().Add(time.Minute)}
	f.path = compositionBaseline.Path(t)
	var err error
	f.db, err = store.Open(t.Context(), f.path, store.DefaultOptions(compositionClock))
	compositionOK(t, err)
	t.Cleanup(func() { compositionOK(t, f.db.Close()) })
	registerCompositionRepository(t, f.db, p.View().Repository)
	request.Assist = new(true)
	_, err = f.db.AcceptBatch(t.Context(), stateport.BatchAcceptance{ReceiveID: request.ReceiveID, Repository: request.Repo, Actor: request.Actor, Runs: []stateport.Acceptance{{Request: request, Prepared: p}}})
	compositionOK(t, err)
	native := &nativefake.Workflows{}
	f.config = argojob.Config{Workflows: native, Runs: f.db, Progress: f.db, Now: func() time.Time { return f.now }}
	_, err = newTestExecutor(t, f.config).Create(t.Context(), p)
	compositionOK(t, err)
	w := native.Object
	n := nativeNode(w.Name, "", wf.NodeRunning, compositionClock().Unix())
	n.Name, n.FinishedAt = w.Name, meta.Time{}
	w.Status.Phase, w.Status.Nodes = wf.WorkflowRunning, wf.Nodes{n.ID: n}
	f.workflow, f.pod = w, nativePod(w, n, 0)
	f.pod.Status.ContainerStatuses[0].State = core.ContainerState{Running: &core.ContainerStateRunning{}}
	f.config.Cache = &nativefake.Cache{WorkflowObject: w, PodObjects: []*core.Pod{f.pod}}
	f.config.Pods = &nativefake.Pods{Object: f.pod, ExecFunc: func(_ context.Context, q argojob.ExecRequest) error {
		_, err := fmt.Fprintf(q.Err, "oberth-hold: {\"t\":\"held\",\"generation\":1,\"heldSince\":%[1]q,\"offered_at\":%[1]q,\"ttl\":1200,\"remaining_ms\":1200000}\n", f.now.Format(time.RFC3339))
		return err
	}}
	f.observer = f.recover(t, f.service(t))
	f.observer.ProcessForTest(t.Context(), w.Name)
	if pickup {
		r, err := f.db.Run(t.Context(), f.id)
		compositionOK(t, err)
		compositionOK(t, f.db.Assist(t.Context(), stateport.Action{Actor: "operator"}, stateport.HoldAction{
			RunID: f.id, Revision: r.Revision, NodeID: n.ID, PodUID: string(f.pod.UID), Kind: "cycle",
			Cycle: &stateport.AssistCycleChange{Operation: "pickup", NativeUID: string(w.UID), Generation: 1},
		}))
	}
	return f
}

func (f *nativeLossFixture) service(t *testing.T) *service.Service {
	t.Helper()
	return conditionalService(t, f.db, f.db, func(c *service.Config) {
		c.Authority, c.Logs, c.Now = stopFinishAuthority{}, availabilityNoLogs{}, f.config.Now
		c.Holds = nativeLossHolds{f: f}
	})
}

func (f *nativeLossFixture) recover(t *testing.T, svc *service.Service) *argojob.Executor {
	t.Helper()
	c := f.config
	c.Reporter = &reportSpy{HoldResultFunc: svc.ObserveHold, HeldFunc: svc.Held, FinishedFunc: func(ctx context.Context, id string, o argojob.Observation) error {
		return svc.Finished(ctx, service.FinishedRun{RunID: id, Status: o.Status, NativePhase: &o.Phase, Reason: o.Reason, Detail: o.Detail, Failure: o.Failure})
	}}
	e := newTestExecutor(t, c)
	compositionOK(t, e.RecoverChildrenForTest(t.Context()))
	return e
}

func (f *nativeLossFixture) end(t *testing.T, scenario string) {
	t.Helper()
	f.now = f.now.Add(2 * time.Minute)
	pods := f.config.Pods.(*nativefake.Pods)
	n := f.workflow.Status.Nodes[f.workflow.Name]
	switch scenario {
	case "slow":
		pods.ExecFunc = func(context.Context, argojob.ExecRequest) error { return context.DeadlineExceeded }
		return
	case "exit 137 without a signal":
		f.terminate(137, "Error")
	case "oom", "oom with opening receipt":
		f.pod.Status.ContainerStatuses[0].State = core.ContainerState{Terminated: &core.ContainerStateTerminated{
			ExitCode: 137, Reason: "OOMKilled", FinishedAt: meta.NewTime(f.now),
			Message: "oberth-hold: command exited 1; held for a fix until 03:51 UTC; an agent can release the hold\n",
		}}
		if scenario == "oom with opening receipt" {
			f.receipt(&n, "", "")
		}
	case "killed with opening receipt":
		f.terminate(137, "Error")
		f.receipt(&n, "", "")
	case "deleted before Argo":
		// The Pod is gone first. Argo ends the node in a later update.
		f.config.Cache.(*nativefake.Cache).PodObjects, pods.Object = nil, nil
		f.observer.ProcessForTest(t.Context(), f.workflow.Name)
		f.assertNoEnd(t)
		n.Message = "pod deleted"
	case "drained after a signal", "deleted after a signal", "deleting after a signal", "evicted after a signal":
		f.endAfterSignal(scenario)
		f.receipt(&n, "", "signal: terminated")
	case "deleted after restart", "slow Pod read":
		f.config.Cache.(*nativefake.Cache).PodObjects, pods.Object = nil, nil
		if scenario == "slow Pod read" {
			pods.GetFunc = func() (*core.Pod, error) { return nil, context.DeadlineExceeded }
		}
	case "evicted before pickup":
		f.pod.Status.Phase, f.pod.Status.Reason = core.PodFailed, "Evicted"
	case "node gone":
		f.pod.Status.Phase, f.pod.Status.Reason = core.PodFailed, "NodeLost"
	}
	n.Phase, n.FinishedAt = wf.NodeFailed, meta.NewTime(f.now)
	f.workflow.Status.Nodes[n.ID] = n
}

// Deletion, eviction and a node drain all stop the helper with a signal first.
func (f *nativeLossFixture) endAfterSignal(scenario string) {
	f.terminate(1, "Error")
	switch scenario {
	case "drained after a signal":
		f.pod.Status.Phase, f.pod.Status.Reason = core.PodFailed, "Terminated"
	case "evicted after a signal":
		f.pod.Status.Phase, f.pod.Status.Reason = core.PodFailed, "Evicted"
	case "deleting after a signal":
		f.pod.DeletionTimestamp = new(meta.NewTime(f.now))
	case "deleted after a signal":
		f.config.Cache.(*nativefake.Cache).PodObjects, f.config.Pods.(*nativefake.Pods).Object = nil, nil
	}
}

func (f *nativeLossFixture) terminate(exit int32, reason string) {
	f.pod.Status.ContainerStatuses[0].State = core.ContainerState{Terminated: &core.ContainerStateTerminated{
		ExitCode: exit, Reason: reason, FinishedAt: meta.NewTime(f.now),
	}}
}

func (f *nativeLossFixture) receipt(n *wf.NodeStatus, outcome, reason string) {
	body := fmt.Sprintf(`{"pod_uid":%q,"generation":1,"original_exit":1,"outcome":%q,"reason":%q}`, f.pod.UID, outcome, reason)
	n.Outputs = &wf.Outputs{Parameters: []wf.Parameter{{Name: "oberth-hold-result", Value: wf.AnyStringPtr(body)}}}
}

func (f *nativeLossFixture) holdEnds(t *testing.T) []model.HoldEnd {
	t.Helper()
	list, err := f.service(t).PrepareRunHoldList(t.Context(), apicontract.Caller{Actor: requestForProgress().Actor}, apicontract.RunHoldListArgs{ID: f.id})
	page, err := readLossView(t, list, err)
	compositionOK(t, err)
	return page.HoldEnds
}

func (f *nativeLossFixture) assertNoEnd(t *testing.T) {
	t.Helper()
	if ends := f.holdEnds(t); len(ends) != 0 {
		t.Fatalf("a hold ended before Argo settled its node: %+v", ends)
	}
}

func (f *nativeLossFixture) assertAuthoredExit(t *testing.T) {
	t.Helper()
	steps, err := f.db.Steps(t.Context(), f.id)
	compositionOK(t, err)
	if len(steps) != 1 || steps[0].DisplayReason != "exited with code 1" {
		t.Fatalf("hold loss changed the authored exit: %+v", steps)
	}
}

func (f *nativeLossFixture) assertViews(t *testing.T, svc *service.Service, cause string, pickup bool) {
	t.Helper()
	ctx, caller := t.Context(), apicontract.Caller{Actor: requestForProgress().Actor}
	list, err := svc.PrepareRunHoldList(ctx, caller, apicontract.RunHoldListArgs{ID: f.id})
	page, err := readLossView(t, list, err)
	compositionOK(t, err)
	if cause == "" {
		if len(page.HoldEnds) != 0 {
			t.Fatal("slow Pod answer ended the hold", page.HoldEnds)
		}
		r, err := f.db.Run(ctx, f.id)
		compositionOK(t, err)
		cycle := "open"
		if f.workflow.Status.Nodes[f.workflow.Name].Fulfilled() && f.pod.Status.ContainerStatuses[0].State.Terminated != nil {
			cycle = "unknown"
		}
		assertPodGapCycle(t, r, cycle)
		return
	}
	if len(page.HoldEnds) != 1 || page.HoldEnds[0].Outcome != "failed" || page.HoldEnds[0].Reason != cause || !page.HoldEnds[0].At.Equal(f.now) {
		t.Fatalf("run_hold_list = %+v, want one failed hold with %q at %s", page.HoldEnds, cause, f.now)
	}
	f.assertRunLoss(t, svc, cause, pickup)
	f.assertLossStats(t, svc, cause)
}

func (f *nativeLossFixture) assertRunLoss(t *testing.T, svc *service.Service, cause string, pickup bool) {
	t.Helper()
	ctx, caller := t.Context(), apicontract.Caller{Actor: requestForProgress().Actor}
	get, err := svc.PrepareRunGet(ctx, caller, apicontract.RunGetArgs{ID: f.id, View: "full"})
	run, err := readLossView(t, get, err)
	compositionOK(t, err)
	if len(run.Steps) != 1 || run.Steps[0].AssistState != "failed" || !strings.Contains(run.Steps[0].AssistDetail, cause) {
		t.Fatalf("run_get step lost the hold ending: %+v", run.Steps)
	}
	if pickup && (len(run.AssistCycles) != 1 || run.AssistCycles[0].Outcome != "failed" || run.AssistCycles[0].Cause != cause || run.AssistCycles[0].FinishedAt == nil) {
		t.Fatalf("run_get cycle lost the hold ending: %+v", run.AssistCycles)
	}
}

func (f *nativeLossFixture) assertLossStats(t *testing.T, svc *service.Service, cause string) {
	t.Helper()
	ctx, caller := t.Context(), apicontract.Caller{Actor: requestForProgress().Actor}
	stats, err := svc.PrepareRunHoldStats(ctx, caller, apicontract.RunHoldStatsArgs{Run: f.id})
	result, err := readLossView(t, stats, err)
	compositionOK(t, err)
	if len(result.Holds) != 1 || result.Holds[0].Outcome != "failed" || result.Holds[0].Cause != cause ||
		len(result.Totals.OutcomeCauses) != 1 || result.Totals.OutcomeCauses[0] != (model.AssistReasonCount{Reason: cause, Count: 1}) || result.Totals.HoldsFailed != 0 {
		t.Fatalf("run_hold_stats lost the hold ending: %+v", result.Holds)
	}
}

func readLossView[T any](t *testing.T, call apicontract.Call[T], err error) (T, error) {
	t.Helper()
	compositionOK(t, err)
	return call(t.Context())
}

type nativeLossHolds struct {
	service.HoldExec
	f *nativeLossFixture
}

func (h nativeLossHolds) List(ctx context.Context, r stateport.Run) ([]model.LiveHold, error) {
	return h.f.observer.LiveHolds(ctx, r)
}

func TestNormalHoldEndingWinsOverNativeLoss(t *testing.T) {
	for _, outcome := range []string{"expired", "cancelled"} {
		t.Run(outcome, func(t *testing.T) {
			f := openNativeLossFixture(t, true)
			f.end(t, "oom")
			if outcome == "expired" {
				n := f.workflow.Status.Nodes[f.workflow.Name]
				h := model.LiveHold{HeldNotice: model.HeldNotice{PodUID: string(f.pod.UID), Generation: 1}}
				seedTerminalReceipt(t, &n, h, "expired")
				f.workflow.Status.Nodes[n.ID] = n
			} else {
				r, err := f.db.Run(t.Context(), f.id)
				compositionOK(t, err)
				_, err = f.db.Cancel(t.Context(), stateport.Action{Actor: "operator", Reason: "new push"}, stateport.RunCancellation{ID: f.id, Revision: r.Revision})
				compositionOK(t, err)
			}
			f.observer.ProcessForTest(t.Context(), f.workflow.Name)
			ctx, caller := t.Context(), apicontract.Caller{Actor: requestForProgress().Actor}
			list, err := f.service(t).PrepareRunHoldList(ctx, caller, apicontract.RunHoldListArgs{ID: f.id})
			page, err := readLossView(t, list, err)
			compositionOK(t, err)
			if len(page.HoldEnds) != 1 || page.HoldEnds[0].Outcome != outcome || strings.HasPrefix(page.HoldEnds[0].Reason, "hold lost:") {
				t.Fatalf("native loss replaced %s: %+v", outcome, page.HoldEnds)
			}
		})
	}
}

// A memory event that killed no helper still labels the ended container
// OOMKilled, and the container ends before Argo has its final receipt.
func TestHoldExpiryWaitsForArgoReceipt(t *testing.T) {
	for _, mode := range []string{"container ended after a memory event", "pod collected before the workflow update"} {
		t.Run(mode, func(t *testing.T) {
			f := openNativeLossFixture(t, true)
			f.now = f.now.Add(20 * time.Minute)
			n := f.workflow.Status.Nodes[f.workflow.Name]
			if mode == "container ended after a memory event" {
				f.terminate(1, "OOMKilled")
				n.Phase, n.TaskResultSynced = wf.NodeFailed, new(false)
				f.workflow.Status.Nodes[n.ID] = n
			} else {
				f.config.Cache.(*nativefake.Cache).PodObjects, f.config.Pods.(*nativefake.Pods).Object = nil, nil
			}
			f.observer.ProcessForTest(t.Context(), f.workflow.Name)
			f.assertNoEnd(t)
			n.Phase, n.FinishedAt, n.TaskResultSynced = wf.NodeFailed, meta.NewTime(f.now), new(true)
			f.receipt(&n, "expired", "assist window")
			f.workflow.Status.Nodes[n.ID] = n
			f.observer.ProcessForTest(t.Context(), f.workflow.Name)
			if ends := f.holdEnds(t); len(ends) != 1 || ends[0].Outcome != "expired" || ends[0].Reason != "assist window" {
				t.Fatalf("the expired hold reads %+v", ends)
			}
		})
	}
}

func TestResumedHoldKilledInRerunClosesItsCycle(t *testing.T) {
	// Only the dispatch intent survived, so the loss must close the hold in the journal.
	f := openNativeLossFixture(t, true)
	r, err := f.db.Run(t.Context(), f.id)
	compositionOK(t, err)
	compositionOK(t, f.db.Assist(t.Context(), stateport.Action{Actor: "operator"}, stateport.HoldAction{
		RunID: f.id, Revision: r.Revision, NodeID: f.workflow.Name, PodUID: string(f.pod.UID), Kind: "cycle",
		Cycle: &stateport.AssistCycleChange{Operation: "resume", NativeUID: string(f.workflow.UID), Generation: 1},
	}))
	f.end(t, "oom with opening receipt")
	f.observer.ProcessForTest(t.Context(), f.workflow.Name)
	f.assertViews(t, f.service(t), "hold lost: out of memory", true)
	r, err = f.db.Run(t.Context(), f.id)
	compositionOK(t, err)
	assertPodGapCycle(t, r, "lost")
}
