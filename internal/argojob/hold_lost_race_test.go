package argojob_test

import (
	"context"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/argojob"
	nativefake "github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestMissingHoldClosesCycleCreatedAfterLossReport(t *testing.T) {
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
	n := nativeNode(w.Name, "", wf.NodeFailed, 1)
	n.Name = w.Name
	w.Status.Phase, w.Status.Nodes = wf.WorkflowRunning, wf.Nodes{n.ID: n}
	c.Cache, c.Pods = &nativefake.Cache{WorkflowObject: w}, &nativefake.Pods{}
	svc := conditionalService(t, db, db)
	reports := 0
	c.Reporter = &reportSpy{HoldResultFunc: func(ctx context.Context, h model.LiveHold) error {
		if h.State != "lost" {
			t.Fatal("expected authoritative loss", h)
		}
		reports++
		return svc.ObserveHold(ctx, h)
	}}
	e := newTestExecutor(t, c)
	compositionOK(t, e.RecoverChildrenForTest(t.Context()))
	e.ProcessForTest(t.Context(), w.Name)
	if reports != 1 {
		t.Fatal("loss report did not precede stale pickup", reports)
	}
	// A reader already obtained this hold before the Pod disappeared. Its
	// pickup can acquire the service gate just after ObserveHold releases it.
	r, err := db.Run(t.Context(), p.View().RunID)
	compositionOK(t, err)
	compositionOK(t, db.Assist(t.Context(), stateport.Action{Actor: "operator"}, stateport.HoldAction{RunID: r.ID, Revision: r.Revision, NodeID: n.ID, PodUID: "gone-pod", Kind: "cycle", Cycle: &stateport.AssistCycleChange{Operation: "pickup", NativeUID: r.Origin.NativeUID(), Generation: 1}}))
	r, err = db.Run(t.Context(), r.ID)
	compositionOK(t, err)
	assertPodGapCycle(t, r, "open")
	e.ProcessForTest(t.Context(), w.Name)
	r, err = db.Run(t.Context(), r.ID)
	compositionOK(t, err)
	assertPodGapCycle(t, r, "lost")
	if r.Status != stepmodel.RunRunning {
		t.Fatal("cycle closure waited for run finish", r.Status)
	}
	revision := r.Revision
	e.ProcessForTest(t.Context(), w.Name)
	r, err = db.Run(t.Context(), r.ID)
	compositionOK(t, err)
	if r.Revision != revision {
		t.Fatal("loss replay repeated a durable write", revision, r.Revision)
	}
}
