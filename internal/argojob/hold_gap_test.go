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
	_, err = argojob.New(c).Create(t.Context(), p)
	compositionOK(t, err)
	w := native.Object
	n := nativeNode(w.Name, "", wf.NodeFailed, compositionClock().Add(-time.Minute).Unix())
	n.Name = w.Name
	pod := nativePod(w, n, 7)
	h := model.LiveHold{HeldNotice: model.HeldNotice{RunID: p.View().RunID, NodeID: n.ID, PodUID: string(pod.UID), Generation: 1, HeldSince: compositionClock().Add(-time.Minute), TTLSeconds: 1200}, PodName: pod.Name}
	cache := &nativefake.Cache{WorkflowObject: w, PodObjects: []*core.Pod{pod}}
	c.Cache, c.Pods = cache, &nativefake.Pods{Object: pod}
	if mode == "observed" {
		n.Phase, n.FinishedAt, w.Status.Phase = wf.NodeRunning, meta.Time{}, wf.WorkflowRunning
		pod.Status.ContainerStatuses[0].State = core.ContainerState{Running: &core.ContainerStateRunning{}}
		c.Pods.(*nativefake.Pods).ExecFunc = func(_ context.Context, q argojob.ExecRequest) error {
			_, err := fmt.Fprintf(q.Err, "oberth-hold: {\"t\":\"held\",\"generation\":1,\"heldSince\":%q,\"ttl\":1200,\"remaining_ms\":60000}\n", h.HeldSince.Format(time.RFC3339))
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
	e := argojob.New(c)
	compositionOK(t, e.RecoverChildrenForTest(t.Context()))
	e.ProcessForTest(t.Context(), w.Name)
	r, err := db.Run(t.Context(), h.RunID)
	compositionOK(t, err)
	want := "expired"
	if mode == "observed" {
		want = "open"
	}
	if len(r.Assistance.Cycles) != 1 || r.Assistance.Cycles[0].Outcome != want || r.Assistance.Cycles[0].Actor != "" || r.Assistance.Count != 0 {
		t.Fatal("hold did not open a native offer cycle", r.Assistance)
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
