package argojob_test

import (
	"context"
	"errors"
	"testing"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/argojob"
	nativefake "github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
	core "k8s.io/api/core/v1"
)

func TestReviewHoldReceiptArrivesAfterFailedPhase(t *testing.T) {
	p := defaultEvidenceAdmission(t)
	s := compositionStore(t)
	registerCompositionRepository(t, s, p.View().Repository)
	request := requestForProgress()
	request.Assist = new(true)
	_, err := s.AcceptBatch(t.Context(), stateport.BatchAcceptance{ReceiveID: request.ReceiveID, Repository: request.Repo, Actor: request.Actor, Runs: []stateport.Acceptance{{Request: request, Prepared: p}}})
	compositionOK(t, err)
	native := &nativefake.Workflows{}
	c := argojob.Config{Workflows: native, Runs: s, Progress: s, Now: compositionClock}
	_, err = newTestExecutor(t, c).Create(t.Context(), p)
	compositionOK(t, err)
	w := native.Object
	n := nativeNode(w.Name, "", wf.NodeFailed, 1)
	n.Name = w.Name
	w.Status.Phase, w.Status.Nodes = wf.WorkflowFailed, wf.Nodes{n.ID: n}
	exit := int32(7)
	pod := nativePod(w, n, exit)
	h := model.LiveHold{HeldNotice: model.HeldNotice{RunID: p.View().RunID, NodeID: n.ID, PodUID: string(pod.UID), Generation: 1}, PodName: pod.Name}
	n.TaskResultSynced = new(false)
	n.Outputs = &wf.Outputs{ExitCode: new("7")}
	w.Status.Phase = wf.WorkflowRunning
	w.Status.Nodes[n.ID] = n
	r, err := s.Run(t.Context(), h.RunID)
	compositionOK(t, err)
	compositionOK(t, s.Assist(t.Context(), stateport.Action{Actor: "operator"}, stateport.HoldAction{RunID: r.ID, Revision: r.Revision, NodeID: n.ID, PodUID: h.PodUID, Kind: "cycle", Cycle: &stateport.AssistCycleChange{Operation: "resume", NativeUID: r.Origin.NativeUID(), Generation: 1}}))
	svc := conditionalService(t, s, s)
	for _, complete := range []bool{false, true} {
		if complete {
			seedTerminalReceipt(t, &n, h, "expired")
			n.TaskResultSynced = new(true)
			w.Status.Nodes[n.ID] = n
			w.Status.Phase = wf.WorkflowFailed
		}
		ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
		c.Progress = s
		if !complete {
			c.Progress = reviewAfterProgress{ProgressStore: s, after: cancel}
		}
		c.Cache = &nativefake.Cache{WorkflowObject: w, PodObjects: []*core.Pod{pod}}
		c.Reporter = &reportSpy{HoldResultFunc: func(ctx context.Context, hold model.LiveHold) error {
			return svc.ObserveHold(ctx, hold)
		}, FinishedFunc: func(ctx context.Context, id string, o argojob.Observation) error {
			defer cancel()
			return svc.Finished(ctx, service.FinishedRun{RunID: id, Status: o.Status, NativePhase: &o.Phase, Reason: o.Reason, Detail: o.Detail, Failure: o.Failure})
		}}
		if err = newTestExecutor(t, c).Run(ctx); !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
		cancel()
	}
	r, err = s.Run(t.Context(), h.RunID)
	compositionOK(t, err)
	if len(r.Assistance.Cycles) != 1 || r.Assistance.Cycles[0].Outcome != "expired" || r.Assistance.Count != 1 || !r.Origin.HasAssistance() {
		t.Fatal("late expiry receipt lost after unsynced failed node", r.Assistance)
	}
}

type reviewAfterProgress struct {
	argojob.ProgressStore
	after func()
}

func (p reviewAfterProgress) SaveProgress(ctx context.Context, id string, value stateport.Progress) error {
	err := p.ProgressStore.SaveProgress(ctx, id, value)
	p.after()
	return err
}
