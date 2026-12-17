package service_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestSavedPatchAdviceUsesRecordedState(t *testing.T) {
	for _, mode := range []string{"sealed", "none", "blocked", "missing digest", "expired", "before expiry", "missing finish", "wrong owner"} {
		t.Run(mode, func(t *testing.T) {
			f := setup(t)
			r := f.seed(stepmodel.RunPassed)
			nextSnapshot(&r)
			r.Origin.AssistRequested, r.Origin.Assisted = true, true
			r.FinishedAt = new(f.c.Now())
			r.Assistance = model.AssistHistory{Count: 1, Patch: model.AssistPatch{State: "sealed", Digest: head, Size: 9, Version: 1}}
			want := "oberth log " + runID
			switch mode {
			case "sealed":
				want = "oberth run patch " + runID + " #commit; push -o oberth.run=1"
			case "none", "blocked":
				r.Assistance.Patch.State = mode
			case "missing digest":
				r.Assistance.Patch.Digest = ""
			case "expired", "before expiry":
				r.FinishedAt = new(f.c.Now().Add(-stateport.AssistPatchRetention))
				if mode == "before expiry" {
					r.FinishedAt = new(r.FinishedAt.Add(time.Nanosecond))
					want = "oberth run patch " + runID + " #commit; push -o oberth.run=1"
				}
			case "missing finish":
				r.FinishedAt = nil
			case "wrong owner":
				r.Origin.AssistDefault, r.Origin.Actor = true, "other"
			}
			f.store.native.SeedRun(r)
			f.holds.PatchFunc = func(context.Context, stateport.Run, apicontract.RunPatchArgs) (apicontract.RunPatch, error) {
				t.Fatal("advice read patch bytes")
				return apicontract.RunPatch{}, nil
			}
			for _, v := range savedPatchViews(t, f, r, caller()) {
				requireNextAdvice(t, v, want)
			}
		})
	}
}

// Include both wait entry points as well as get, commit status and list scope.
func savedPatchViews(t *testing.T, f *fixture, r stateport.Run, a actor.Actor) []stepmodel.RunSummary {
	t.Helper()
	values := readNextViewsAs(t, f, r, a)
	call, err := f.s.PrepareRunWait(t.Context(), apicontract.Caller{Actor: a}, apicontract.RunWaitArgs{ID: r.ID})
	result, err := execute(t.Context(), call, err)
	if err != nil || result.Run == nil {
		t.Fatal("run_wait", err)
	}
	return append(values, *result.Run)
}

func TestSavedPatchAdviceBoundsLongRunID(t *testing.T) {
	f := setup(t)
	r := f.seed(stepmodel.RunPassed)
	nextSnapshot(&r)
	r.ID = strings.Repeat("a", 120)
	r.Origin.AssistRequested, r.Origin.Assisted = true, true
	r.FinishedAt = new(f.c.Now())
	r.Assistance = model.AssistHistory{Count: 1, Patch: model.AssistPatch{State: "sealed", Digest: head, Size: 9, Version: 1}}
	f.store.native.SeedRun(r)
	got, err := f.s.RunGet(t.Context(), caller(), viewQuery{ID: r.ID})
	if err != nil {
		t.Fatal(err)
	}
	requireNextAdvice(t, got.RunSummary, "oberth run list")
}

func TestSavedPatchPushAdviceRequiresOwnedRecordedPatch(t *testing.T) {
	for _, mode := range []string{"sealed", "expired", "none", "foreign"} {
		t.Run(mode, func(t *testing.T) {
			f := setup(t)
			a := caller()
			a.Scope = []string{":push", repository}
			f.store.Actors[a.Fingerprint] = a
			r := f.seed(stepmodel.RunPassed)
			nextSnapshot(&r)
			r.Origin.AssistRequested, r.Origin.Assisted, r.Origin.Actor = true, true, a.Identity
			r.FinishedAt = new(f.c.Now())
			r.Assistance = model.AssistHistory{Count: 1, Patch: model.AssistPatch{State: "sealed", Digest: head, Size: 9, Version: 1}}
			want := "git push oberth HEAD -o oberth.run=1 # review patch and commit first"
			switch mode {
			case "expired":
				r.FinishedAt = new(f.c.Now().Add(-stateport.AssistPatchRetention))
				want = "oberth log " + runID
			case "none":
				r.Assistance.Patch.State = "none"
				want = "oberth log " + runID
			case "foreign":
				r.Origin.Actor = "other"
				want = "oberth log " + runID
			}
			f.store.native.SeedRun(r)
			f.holds.PatchFunc = func(context.Context, stateport.Run, apicontract.RunPatchArgs) (apicontract.RunPatch, error) {
				t.Fatal("push-only advice read patch bytes")
				return apicontract.RunPatch{}, nil
			}
			for _, v := range savedPatchViews(t, f, r, a) {
				if mode == "sealed" && (v.Next == nil || v.Next.Name != "run_patch" || v.Next.Arguments["id"] != r.ID) {
					t.Fatal("MCP pickup must read the patch", v.Next)
				}
				requireNextAdvice(t, v, want)
			}
		})
	}
}
