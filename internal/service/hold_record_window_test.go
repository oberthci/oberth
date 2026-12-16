package service_test

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/store"
)

func TestHoldRecordRefusalWindowKeepsInspectionAndEnd(t *testing.T) {
	f, db, h := observationHoldFixture(t)
	if _, err := claimHold(t, f, holdWorker(), nil); err != nil {
		t.Fatal(err)
	}
	r, err := db.Run(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	q := stateport.HoldRefusal{RunID: r.ID, Step: h.Step, NodeID: h.NodeID, PodUID: h.PodUID, Generation: h.Generation, NativeUID: r.Origin.NativeUID()}
	for i := range 129 {
		q.Reason = fmt.Sprintf("refusal %03d", i)
		if err = db.RefuseHold(t.Context(), stateport.Action{Actor: "repairer"}, q); err != nil {
			t.Fatal(err)
		}
		if i >= 127 {
			call, err := f.s.PrepareRunHoldList(t.Context(), workerCaller(), apicontract.RunHoldListArgs{ID: runID})
			got, err := execute(t.Context(), call, err)
			if err != nil || len(got.Holds) != 1 {
				t.Fatal(got, err)
			}
			checkRefusalWindow(t, got.Holds[0].Refusals, got.Holds[0].RefusalCount, i+1)
		}
	}
	checkRefusalWindowEnd(t, f, db, h)
}

func checkRefusalWindowEnd(t *testing.T, f *fixture, db *store.Store, h model.LiveHold) {
	t.Helper()
	call, err := f.s.PrepareRunGet(t.Context(), workerCaller(), apicontract.RunGetArgs{ID: runID})
	got, err := execute(t.Context(), call, err)
	if err != nil || len(got.AssistCycles) != 1 {
		t.Fatal(got, err)
	}
	checkRefusalWindow(t, got.AssistCycles[0].Refusals, got.AssistCycles[0].RefusalCount, 129)
	h.State = "expired"
	if err = f.s.ObserveHold(t.Context(), h); err != nil {
		t.Fatal(err)
	}
	page, err := db.Events(t.Context(), stateport.EventFilter{RunIDs: []string{runID}, Kinds: []model.EventKind{model.EventRunHoldEnded}, InitialHistory: true, Limit: 20})
	if err != nil || len(page.Events) != 1 {
		t.Fatal(page, err)
	}
	var end model.HoldEnd
	if err = json.Unmarshal(page.Events[0].Data, &end); err != nil {
		t.Fatal(err)
	}
	if len(page.Events[0].Data) > model.MaxEventDataBytes || end.RefusalCount != 129 || len(end.Refusals) == 0 || len(end.Refusals) >= 128 {
		t.Fatal("end did not preserve bounded refusal coverage", end)
	}
	checkRefusalSuffix(t, end.Refusals, 129)
}

func checkRefusalWindow(t *testing.T, refusals []model.HoldRefusal, total, want int) {
	t.Helper()
	if total != want || len(refusals) != 128 {
		t.Fatal("incorrect refusal coverage", total, len(refusals), want)
	}
	checkRefusalSuffix(t, refusals, want)
}

func checkRefusalSuffix(t *testing.T, refusals []model.HoldRefusal, want int) {
	t.Helper()
	if refusals[0].Reason != fmt.Sprintf("refusal %03d", want-len(refusals)) || refusals[len(refusals)-1].Reason != fmt.Sprintf("refusal %03d", want-1) {
		t.Fatal("incorrect refusal order", refusals[0], refusals[len(refusals)-1])
	}
}
