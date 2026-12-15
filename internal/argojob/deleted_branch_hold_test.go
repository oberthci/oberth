package argojob_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestDeletedBranchStopsHeldAndUnknownWorkflows(t *testing.T) {
	t.Parallel()
	for _, unknown := range []bool{false, true} {
		for _, picked := range []bool{false, true} {
			t.Run(map[bool]string{false: "held", true: "unknown"}[unknown]+map[bool]string{false: "/offered", true: "/picked"}[picked], func(t *testing.T) {
				t.Parallel()
				checkDeletedHeldRun(t, unknown, picked)
			})
		}
	}
}

func checkDeletedHeldRun(t *testing.T, unknown, picked bool) {
	t.Helper()
	f := newHeldDeathFixture(t)
	h := model.LiveHold{HeldNotice: model.HeldNotice{RunID: f.b.RunID, NodeID: f.n.ID, PodUID: string(f.pod.UID), Generation: 1, HeldSince: compositionClock(), SecondsAfterOpen: 1200}, PodName: f.pod.Name, State: "held"}
	if !unknown || picked {
		compositionOK(t, f.svc.ObserveHold(t.Context(), h))
	}
	r, err := f.s.Run(t.Context(), f.b.RunID)
	compositionOK(t, err)
	if picked {
		compositionOK(t, f.s.Assist(t.Context(), stateport.Action{Actor: "operator"}, stateport.HoldAction{RunID: r.ID, Revision: r.Revision, NodeID: h.NodeID, PodUID: h.PodUID, Kind: "cycle", Cycle: &stateport.AssistCycleChange{Operation: "pickup", NativeUID: r.Origin.NativeUID(), Generation: 1}}))
	}
	if unknown {
		f.c.Pods.(*fake.Pods).ExecFunc = func(context.Context, argojob.ExecRequest) error { return errors.New("helper unavailable") }
	}
	request := requestForProgress()
	request.ReceiveID, request.PreviousSHA, request.ObjectSHA, request.CommitSHA = "deletion", request.ObjectSHA, "", nil
	d := stateport.BranchDeletion{Request: request, Publication: model.Publication{ID: "delete-held", Repo: request.Repo, Ref: request.Ref, Actor: request.Actor.Identity, PreviousSHA: new(request.PreviousSHA)}}
	_, err = f.s.AcceptBatch(t.Context(), deletionBatch(d))
	compositionOK(t, err)
	checkDeletedHoldClosure(t, f, !unknown || picked)
	if picked {
		r, err = f.s.Run(t.Context(), r.ID)
		compositionOK(t, err)
		assertPodGapCycle(t, r, "canceled")
	}
	f.reopen(t)
	f.e.ProcessForTest(t.Context(), f.w.Name)
	w := f.c.Workflows.(*fake.Workflows).Object
	if w.Spec.Shutdown != wf.ShutdownStrategyStop {
		t.Fatal("held workflow did not receive Stop", w.Spec.Shutdown)
	}
}

func checkDeletedHoldClosure(t *testing.T, f *heldDeathFixture, offered bool) {
	t.Helper()
	rows, _, err := f.s.Audit(t.Context(), 0, 100)
	compositionOK(t, err)
	closed := false
	for _, row := range rows {
		if row.Action != "run.assist" {
			continue
		}
		var audit stateport.HoldAudit
		compositionOK(t, json.Unmarshal([]byte(row.Details), &audit))
		if audit.Kind == "offer" && audit.Cycle != nil && audit.Cycle.Outcome == "canceled" {
			closed = true
		}
	}
	if closed != offered {
		t.Fatal("deletion lost an offered interval or invented one", rows)
	}
}
