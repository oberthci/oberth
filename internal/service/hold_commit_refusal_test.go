package service_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestHoldCommitRefusalUsesOnlyResolvedBinding(t *testing.T) {
	for _, selector := range []string{"exact", "stale", "missing", "ambiguous"} {
		t.Run(selector, func(t *testing.T) { checkHoldCommitRefusal(t, selector) })
	}
}

func checkHoldCommitRefusal(t *testing.T, selector string) {
	t.Helper()
	f := heldFixture(t)
	h := fixtureHold(runID)
	q := apicontract.RunResumeArgs{ID: runID, Step: h.Step, PodUID: h.PodUID, HoldGeneration: h.Generation, Commit: head, FromStep: "gen"}
	switch selector {
	case "stale":
		q.PodUID = "unchecked-pod"
		q.HoldGeneration++
	case "missing":
		q.Step = "unchecked-step"
	case "ambiguous":
		q.Step = ""
		other := h
		other.NodeID = "other-node"
		other.Step = "other-step"
		f.holds.setLive(runID, []model.LiveHold{h, other})
	}
	f.c.Holds = f.holds
	f.restart(t)
	f.holds.ContinueFunc = func(context.Context, stateport.Run, apicontract.RunResumeArgs) (apicontract.ResumeResult, bool, error) {
		t.Fatal("commit refusal continued native dispatch")
		return apicontract.ResumeResult{}, false, nil
	}
	f.holds.ResumeFunc = func(context.Context, stateport.Run, model.LiveHold, service.HoldResumption) error {
		t.Fatal("commit refusal resumed")
		return nil
	}
	call, err := f.s.PrepareRunResume(t.Context(), workerCaller(), q)
	if _, err = execute(t.Context(), call, err); err == nil || publicerr.Classify(err).Reason() != "commit excludes patch and from_step" {
		t.Fatal(err)
	}
	rows := f.store.native.Audits()
	if len(rows) != 1 {
		t.Fatal("unexpected native effects", rows)
	}
	var got stateport.HoldAudit
	if err = json.Unmarshal([]byte(rows[0].Details), &got); err != nil {
		t.Fatal(err)
	}
	checkCommitRefusalBinding(t, got, h, selector == "missing" || selector == "ambiguous")
}

func checkCommitRefusalBinding(t *testing.T, got stateport.HoldAudit, h model.LiveHold, unresolved bool) {
	t.Helper()
	if unresolved {
		if got.Step != "" || got.PodUID != "" || got.Cycle != nil {
			t.Fatal("unchecked selector persisted", got)
		}
	} else if got.Step != h.Step || got.PodUID != h.PodUID || got.NodeID != h.NodeID || got.Cycle == nil || got.Cycle.Generation != h.Generation {
		t.Fatal("trusted binding missing", got)
	}
}
