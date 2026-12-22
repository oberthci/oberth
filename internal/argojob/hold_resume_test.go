package argojob_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"testing"
	"testing/synctest"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
	statefake "github.com/oberthci/oberth/internal/stateport/fake"
	"github.com/oberthci/oberth/internal/stepmodel"
)

type liveResumeFixture struct {
	config             argojob.Config
	request            argojob.HoldResumeRequest
	pods               *fake.Pods
	writes, dispatches int
	accepted, unknown  bool
	before             func(context.Context) error
}

func liveResume(t *testing.T) *liveResumeFixture {
	t.Helper()
	return liveResumeKind(t, "review-inline-dag-script")
}

func liveResumeKind(t *testing.T, kind string) *liveResumeFixture {
	t.Helper()
	config, b, _ := preparedInlineHold(t, kind)
	pods := config.Pods.(*fake.Pods)
	owner := config.Runs.(*statefake.Runs)
	r, err := owner.Run(t.Context(), b.RunID)
	compositionOK(t, err)
	r.Origin.AssistRequested = true
	r.Status = stepmodel.RunRunning
	owner.SeedRun(r)
	compositionOK(t, owner.BindWorkflow(t.Context(), stateport.Action{Actor: "operator"}, b))
	f := &liveResumeFixture{config: config, pods: pods}
	h := model.LiveHold{HeldNotice: model.HeldNotice{RunID: b.RunID, Step: "inline", NodeID: "held", PodUID: string(pods.Object.UID), Generation: 1, HeldSince: time.Unix(100, 0), SecondsAfterOpen: 1200}, State: "held", PodName: pods.Object.Name, OriginalExit: 7, RemainingMS: 60000}
	w := config.Workflows.(*fake.Workflows).Object
	n := w.Status.Nodes[h.NodeID]
	n.StartedAt.Time = h.HeldSince.Add(-time.Second)
	w.Status.Nodes[h.NodeID] = n
	f.request = argojob.HoldResumeRequest{Binding: b, Hold: h, BeforeResume: f.acceptCycle, BeforeDispatch: f.dispatchCycle}
	pods.ExecFunc = f.transport
	return f
}
func TestAssistResumeNativeDispatchOnce(t *testing.T) {
	f := liveResume(t)
	f.unknown = true
	e := newTestExecutor(t, f.config)
	if err := e.HoldResume(t.Context(), f.request); err != nil {
		t.Fatal("lost reply did not reconcile receipt", err)
	}
	if f.dispatches != 1 || f.writes != 1 || f.pods.Deletes != 0 {
		t.Fatal("resume replaced Pod or repeated dispatch", f.dispatches, f.writes, f.pods.Deletes)
	}
	// A repeated request observes the in-flight operation and never redispatches.
	if err := e.HoldResume(t.Context(), f.request); err == nil {
		t.Fatal("running command was accepted as a live hold")
	}
	if f.dispatches != 1 {
		t.Fatal("unknown dispatch replayed")
	}
}
func TestAssistResumeNativeAuditFence(t *testing.T) {
	f := liveResume(t)
	f.before = func(context.Context) error { return errors.New("audit failed") }
	if err := newTestExecutor(t, f.config).HoldResume(t.Context(), f.request); err == nil || f.dispatches != 0 {
		t.Fatal("resume escaped acceptance fence", err, f.dispatches)
	}
}
func TestAssistResumeNativeAbandonFence(t *testing.T) {
	f := liveResume(t)
	f.before = func(ctx context.Context) error {
		owner := f.config.Runs.(*statefake.Runs)
		r, err := owner.Run(ctx, f.request.Binding.RunID)
		if err != nil {
			return err
		}
		h := f.request.Hold
		return owner.Assist(ctx, stateport.Action{Actor: "operator"}, stateport.HoldAction{RunID: r.ID, Step: h.Step, NodeID: h.NodeID, PodUID: h.PodUID, Kind: "abandon", Revision: r.Revision})
	}
	if err := newTestExecutor(t, f.config).HoldResume(t.Context(), f.request); err == nil || f.dispatches != 0 {
		t.Fatal("abandoned cycle dispatched", err, f.dispatches)
	}
}
func TestInspectedStateNeverReachesSecretFix(t *testing.T) {
	for _, dynamic := range []bool{false, true} {
		f := liveResume(t)
		owner := f.config.Runs.(*statefake.Runs)
		r, err := owner.Run(t.Context(), f.request.Binding.RunID)
		compositionOK(t, err)
		r.Admission.Plan.Entries[0].SecretRoute = true
		r.Admission.Plan.Entries[0].Dynamic = dynamic
		owner.SeedRun(r)
		if err := newTestExecutor(t, f.config).HoldResume(t.Context(), f.request); err == nil || f.writes != 0 || f.dispatches != 0 {
			t.Fatal("secret or unresolved remaining entry reached dispatch", err, f.writes, f.dispatches)
		}
	}
}

func TestAssistRestartUnknownNativeDispatch(t *testing.T) {
	f := liveResume(t)
	f.unknown = true
	transport := f.pods.ExecFunc
	e := newTestExecutor(t, f.config)
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		observed := false
		f.pods.ExecFunc = func(ctx context.Context, q argojob.ExecRequest) error {
			if q.Command[1] == "status" && f.accepted {
				if len(q.Command) > 4 {
					return errors.New("receipt temporarily unavailable")
				}
				observed = true
				cancel()
			}
			return transport(ctx, q)
		}
		if err := e.HoldResume(ctx, f.request); err == nil {
			t.Fatal("unknown receipt was reported as acknowledged")
		}
		before := f.config.Workflows.(*fake.Workflows).Posts
		if err := newTestExecutor(t, f.config).Run(ctx); err != nil && !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
		if !observed || f.dispatches != 1 || f.config.Workflows.(*fake.Workflows).Posts != before {
			t.Fatal("restart replayed or skipped observation", observed, f.dispatches)
		}
	})
}

func (f *liveResumeFixture) acceptCycle(ctx context.Context) (string, error) {
	f.writes++
	owner := f.config.Runs
	h, b := f.request.Hold, f.request.Binding
	current, err := owner.Run(ctx, b.RunID)
	if err != nil {
		return "", err
	}
	q := stateport.HoldAction{RunID: b.RunID, Step: h.Step, NodeID: h.NodeID, PodUID: h.PodUID, Kind: "cycle", Revision: current.Revision, Cycle: &stateport.AssistCycleChange{Operation: "reserve", NativeUID: b.Workflow.UID, Generation: h.Generation, RestartCount: h.RestartCount}}
	if h.OriginalExit > 0 && h.OriginalExit <= 255 {
		q.FailedExit = new(h.OriginalExit)
	}
	if err = owner.Assist(ctx, stateport.Action{Actor: "operator"}, q); err != nil {
		return "", err
	}
	if f.before != nil {
		if err = f.before(ctx); err != nil {
			return "", err
		}
	}
	cycle, err := owner.AssistCycle(ctx, q)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("cycle-%d", cycle.Sequence), nil
}
func (f *liveResumeFixture) dispatchCycle(ctx context.Context) error {
	h, b := f.request.Hold, f.request.Binding
	current, err := f.config.Runs.Run(ctx, b.RunID)
	if err != nil {
		return err
	}
	return f.config.Runs.Assist(ctx, stateport.Action{Actor: "operator"}, stateport.HoldAction{RunID: b.RunID, Step: h.Step, NodeID: h.NodeID, PodUID: h.PodUID, Kind: "cycle", Revision: current.Revision, Cycle: &stateport.AssistCycleChange{Operation: "resume", NativeUID: b.Workflow.UID, Generation: h.Generation, RestartCount: h.RestartCount}})
}
func (f *liveResumeFixture) transport(_ context.Context, q argojob.ExecRequest) error {
	generation, id := frameIdentity(q.Command)
	reply := map[string]any{"t": "held", "generation": generation, "operation_id": id, "heldSince": f.request.Hold.HeldSince, "offered_at": f.request.Hold.HeldSince, "ttl": 1200, "remaining_ms": 60000, "original_exit": f.request.Hold.OriginalExit}
	if f.accepted {
		reply["t"] = "rerunning"
	}
	if q.Command[1] == "rerun" {
		f.dispatches++
		f.accepted = true
		reply["t"] = "rerunning"
		if f.unknown {
			return errors.New("reply lost")
		}
	}
	_, _ = fmt.Fprint(q.Err, "oberth-hold: ")
	return json.NewEncoder(q.Err).Encode(reply)
}
func frameIdentity(command []string) (int64, string) {
	id := ""
	generation := int64(1)
	for i := 2; i+1 < len(command); i += 2 {
		switch command[i] {
		case "--operation-id":
			id = command[i+1]
		case "--generation":
			generation, _ = strconv.ParseInt(command[i+1], 10, 64)
		}
	}
	return generation, id
}

func TestAssistGenerationNoticesNative(t *testing.T) {
	f := liveResume(t)
	reporter := f.config.Reporter.(*reportSpy)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	generation := int64(1)
	f.pods.ExecFunc = func(_ context.Context, q argojob.ExecRequest) error {
		_, _ = fmt.Fprint(q.Err, "oberth-hold: ")
		return json.NewEncoder(q.Err).Encode(map[string]any{"t": "held", "generation": generation, "heldSince": f.request.Hold.HeldSince, "offered_at": f.request.Hold.HeldSince, "ttl": 1200, "remaining_ms": 60000, "original_exit": 7})
	}
	reporter.HeldFunc = func(_ context.Context, h model.HeldNotice) error {
		if h.Generation == 3 {
			cancel()
		} else {
			generation++
		}
		return nil
	}
	err := newTestExecutor(t, f.config).Run(ctx)
	if err != nil && !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	if len(reporter.Holds) != 3 {
		t.Fatal("native notice dedupe lost a generation", reporter.Holds)
	}
}
func TestAssistNativePodLossClosesObservation(t *testing.T) {
	f := liveResume(t)
	w := f.config.Workflows.(*fake.Workflows).Object
	n := w.Status.Nodes[f.request.Hold.NodeID]
	n.Phase = wf.NodeFailed
	w.Status.Nodes[n.ID] = n
	f.config.Cache.(*fake.Cache).PodObjects = nil
	// Loss requires absence from the API as well as the informer cache.
	f.pods.Object = nil
	reporter := f.config.Reporter.(*reportSpy)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	observed := false
	reporter.HoldResultFunc = func(_ context.Context, h model.LiveHold) error {
		if h.State == "lost" && h.NodeID == f.request.Hold.NodeID {
			observed = true
			cancel()
		}
		return nil
	}
	err := newTestExecutor(t, f.config).Run(ctx)
	if err != nil && !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	if !observed {
		t.Fatal("missing held Pod did not produce a loss observation")
	}
}

func TestAssistRunningPodGapClosesOnlyAfterVerdict(t *testing.T) {
	p := defaultEvidenceAdmission(t)
	s := compositionStore(t)
	registerCompositionRepository(t, s, p.View().Repository)
	request := requestForProgress()
	request.Assist = new(true)
	_, err := s.AcceptBatch(t.Context(), stateport.BatchAcceptance{ReceiveID: request.ReceiveID, Repository: request.Repo, Actor: request.Actor, Runs: []stateport.Acceptance{{Request: request, Prepared: p}}})
	compositionOK(t, err)
	native := &fake.Workflows{}
	c := argojob.Config{Workflows: native, Runs: s, Progress: s, Now: compositionClock}
	_, err = newTestExecutor(t, c).Create(t.Context(), p)
	compositionOK(t, err)
	w := native.Object
	n := nativeNode(w.Name, "", wf.NodeRunning, 1)
	n.Name = w.Name
	w.Status.Phase, w.Status.Nodes = wf.WorkflowRunning, wf.Nodes{n.ID: n}
	pod := nativePod(w, n, 0)
	h := model.HeldNotice{RunID: p.View().RunID, NodeID: n.ID, PodUID: string(pod.UID), Generation: 1, HeldSince: compositionClock(), SecondsAfterOpen: 1200}
	svc := conditionalService(t, s, s)
	compositionOK(t, svc.Held(t.Context(), h))
	r, err := s.Run(t.Context(), h.RunID)
	compositionOK(t, err)
	compositionOK(t, s.Assist(t.Context(), stateport.Action{Actor: "operator"}, stateport.HoldAction{RunID: r.ID, Revision: r.Revision, NodeID: h.NodeID, PodUID: h.PodUID, Kind: "cycle", Cycle: &stateport.AssistCycleChange{Operation: "pickup", NativeUID: r.Origin.NativeUID(), Generation: h.Generation}}))
	c.Cache = &fake.Cache{WorkflowObject: w} // The Running node has no cached Pod.
	results, verdicts := 0, 0
	c.Reporter = &reportSpy{HoldResultFunc: func(ctx context.Context, hold model.LiveHold) error {
		results++
		return svc.ObserveHold(ctx, hold)
	}, FinishedFunc: func(ctx context.Context, id string, o argojob.Observation) error {
		verdicts++
		return svc.Finished(ctx, service.FinishedRun{RunID: id, Status: o.Status, NativePhase: &o.Phase, Reason: o.Reason, Detail: o.Detail, Failure: o.Failure})
	}}
	e := newTestExecutor(t, c)
	compositionOK(t, e.RecoverChildrenForTest(t.Context()))
	e.ProcessForTest(t.Context(), w.Name)
	r, err = s.Run(t.Context(), h.RunID)
	compositionOK(t, err)
	if results != 0 || verdicts != 0 {
		t.Fatal("Running Pod gap reported a result or closed the cycle", results, verdicts, r.Assistance.Cycles)
	}
	assertPodGapCycle(t, r, "open")
	// A Workflow verdict can arrive without a terminal receipt for this node.
	w.Status.Phase = wf.WorkflowFailed
	e.ProcessForTest(t.Context(), w.Name)
	r, err = s.Run(t.Context(), h.RunID)
	compositionOK(t, err)
	if results != 0 || verdicts != 1 || r.Status != stepmodel.RunFailed {
		t.Fatal("run verdict did not close the unreported cycle", results, verdicts, r.Status, r.Assistance.Cycles)
	}
	assertPodGapCycle(t, r, "unknown")
}

func assertPodGapCycle(t *testing.T, r stateport.Run, outcome string) {
	t.Helper()
	if len(r.Assistance.Cycles) != 1 {
		t.Fatal("Pod gap cycle missing", r.Assistance.Cycles)
	}
	c := r.Assistance.Cycles[0]
	if c.Outcome != outcome || (c.FinishedAt == nil) != (outcome == "open") {
		t.Fatal("Pod gap cycle closure", outcome, c)
	}
}

func TestAssistReleaseReplyBindsIdentity(t *testing.T) {
	for _, field := range []string{"generation", "operation"} {
		t.Run(field, func(t *testing.T) {
			f := liveResume(t)
			transport := f.pods.ExecFunc
			releases := 0
			f.pods.ExecFunc = func(ctx context.Context, q argojob.ExecRequest) error {
				if q.Command[1] == "status" {
					return transport(ctx, q)
				}
				releases++
				generation, id := frameIdentity(q.Command)
				if field == "generation" {
					generation++
				} else {
					id = "cycle-1"
				}
				_, err := fmt.Fprintf(q.Err, "oberth-hold: {\"t\":\"closed\",\"generation\":%d,\"operation_id\":%q}\n", generation, id)
				return err
			}
			if err := newTestExecutor(t, f.config).Abandon(t.Context(), f.request.Binding, f.request.Hold); err == nil {
				t.Fatal("release accepted a different generation/operation")
			}
			if releases != 1 {
				t.Fatal("release reply fence was not exercised", releases)
			}
		})
	}
}
