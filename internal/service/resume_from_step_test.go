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
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestResumeFromStepForwardsAndAudits(t *testing.T) {
	f := heldFixture(t)
	h := fixtureHold(runID)
	f.holds.ResumeFunc = func(ctx context.Context, _ stateport.Run, held model.LiveHold, q service.HoldResumption) error {
		if held.PodUID != h.PodUID || q.FromStep != "gen" || q.Patch != "submitted" {
			t.Fatal("selector lost", held, q.FromStep)
		}
		_, err := acceptHeldDispatch(ctx, q)
		return err
	}
	q := apicontract.RunResumeArgs{ID: runID, Step: h.Step, PodUID: h.PodUID, HoldGeneration: h.Generation, FromStep: "gen", Patch: "submitted"}
	call, err := f.s.PrepareRunResume(t.Context(), workerCaller(), q)
	if err != nil {
		t.Fatal(err)
	}
	out, err := call(t.Context())
	if err != nil || out.Run != runID || out.Cycle != 1 {
		t.Fatal(out, err)
	}
	checkFromStepAudit(t, f.store.native.Audits())
}

func checkFromStepAudit(t *testing.T, audits []model.AuditAction) {
	t.Helper()
	count := 0
	for _, a := range audits {
		var audit stateport.HoldAudit
		if err := json.Unmarshal([]byte(a.Details), &audit); err != nil {
			t.Fatal(err)
		}
		if audit.Cycle != nil && audit.Cycle.Operation == "resume" {
			count++
			if audit.FromStep != "gen" {
				t.Fatal("durable target missing", audit)
			}
		}
	}
	if count != 1 {
		t.Fatal("missing resume intent", count)
	}
}

func TestResumeFromStepKeepsHoldIdentityFence(t *testing.T) {
	for _, scenario := range []string{"pod", "generation"} {
		t.Run(scenario, func(t *testing.T) {
			f := heldFixture(t)
			h := fixtureHold(runID)
			q := apicontract.RunResumeArgs{ID: runID, Step: h.Step, PodUID: h.PodUID, HoldGeneration: h.Generation, FromStep: "gen"}
			if scenario == "pod" {
				q.PodUID = "stale"
			} else {
				q.HoldGeneration++
			}
			f.holds.ResumeFunc = func(context.Context, stateport.Run, model.LiveHold, service.HoldResumption) error {
				t.Fatal("stale hold dispatched")
				return nil
			}
			call, err := f.s.PrepareRunResume(t.Context(), workerCaller(), q)
			if err == nil {
				_, err = call(t.Context())
			}
			if err == nil {
				t.Fatal("stale upstream request accepted")
			}
		})
	}
}

func TestResumeFromStepRefusedOnTerminalRun(t *testing.T) {
	f := heldFixture(t)
	r, err := f.store.Run(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	r.Status = stepmodel.RunFailed
	f.store.native.SeedRun(r)
	call, err := f.s.PrepareRunResume(t.Context(), workerCaller(), apicontract.RunResumeArgs{ID: runID, Commit: head, FromStep: "gen"})
	if err == nil {
		_, err = call(t.Context())
	}
	if err == nil || publicerr.Classify(err).Reason() != "failed run needs terminal resume" {
		t.Fatal("terminal retry accepted from_step", err)
	}
}

func TestResumeFromStepContinuationUsesResumeAuthority(t *testing.T) {
	f := heldFixture(t)
	f.c.Holds = f.holds
	f.restart(t)
	h := fixtureHold(runID)
	calls := 0
	f.holds.ContinueFunc = func(_ context.Context, r stateport.Run, q apicontract.RunResumeArgs) (apicontract.ResumeResult, bool, error) {
		calls++
		if q.FromStep != "gen" || q.PodUID != h.PodUID {
			t.Fatal(q)
		}
		return apicontract.ResumeResult{Run: r.ID, Mode: "held", Cycle: 1}, true, nil
	}
	// No live hold is needed to finish a previously accepted native dispatch.
	f.holds.setLive(runID, nil)
	q := apicontract.RunResumeArgs{ID: runID, FromStep: "gen", PodUID: h.PodUID, HoldGeneration: h.Generation}
	call, err := f.s.PrepareRunResume(t.Context(), workerCaller(), q)
	if err != nil {
		t.Fatal(err)
	}
	out, err := call(t.Context())
	if err != nil || out.Cycle != 1 || calls != 1 {
		t.Fatal(out, err, calls)
	}
	delete(f.store.Actors, caller().Fingerprint)
	if _, err = call(t.Context()); err == nil || calls != 1 {
		t.Fatal("revoked actor finished retry", err, calls)
	}
}
