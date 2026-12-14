package service_test

import (
	"context"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestSavedPatchAdviceRequiresSuccessfulCurrentRead(t *testing.T) {
	for _, tc := range []struct {
		mode, want string
		reads      int
	}{
		{"readable", "oberth run patch " + runID + " #commit; push -o oberth.run=1", 3},
		{"expired", "oberth log " + runID, 3},
		{"gone source", "oberth log " + runID, 3},
		{"missing checkpoint", "oberth log " + runID, 3},
		{"secret", "oberth log " + runID, 3},
		{"changed digest", "oberth log " + runID, 3},
		{"not available", "oberth log " + runID, 3},
		{"wrong owner", "oberth log " + runID, 0},
	} {
		t.Run(tc.mode, func(t *testing.T) { checkSavedPatchAdvice(t, tc.mode, tc.want, tc.reads) })
	}
}

func checkSavedPatchAdvice(t *testing.T, mode, want string, reads int) {
	t.Helper()
	f := setup(t)
	r := f.seed(stepmodel.RunPassed)
	nextSnapshot(&r)
	r.Origin.AssistRequested, r.Origin.Assisted = true, true
	r.FinishedAt = new(f.c.Now())
	r.Assistance = model.AssistHistory{Count: 1, Patch: model.AssistPatch{State: "sealed", Digest: head, Size: 9, Version: 1}}
	if mode == "wrong owner" {
		r.Origin.AssistDefault = true
		r.Origin.Actor = "other"
	}
	f.store.native.SeedRun(r)
	calls := 0
	f.holds.PatchFunc = func(_ context.Context, current stateport.Run, q apicontract.RunPatchArgs) (apicontract.RunPatch, error) {
		calls++
		if current.ID != r.ID || q.MaxBytes != 1 {
			t.Fatal("offer bypassed canonical patch selection", current.ID, q)
		}
		return savedPatchAdviceReply(mode)
	}
	for _, v := range readNextViews(t, f, r) {
		requireNextAdvice(t, v, want)
	}
	if calls != reads {
		t.Fatal("single views or list probed the wrong patch scope", calls, reads)
	}
}

func savedPatchAdviceReply(mode string) (apicontract.RunPatch, error) {
	switch mode {
	case "expired", "gone source":
		reason := stateport.AssistPatchExpired
		if mode == "gone source" {
			reason = stateport.AssistPatchSourceGone
		}
		return apicontract.RunPatch{}, publicerr.New(publicerr.InvalidTransition, reason, "Push your reviewed patch for a fresh run.", nil)
	case "missing checkpoint", "secret":
		return apicontract.RunPatch{}, publicerr.New(publicerr.InvalidTransition, "Patch read refused.", "Push your reviewed patch for a fresh run.", nil)
	case "changed digest":
		return apicontract.RunPatch{Available: true, SHA256: "changed", Version: 1}, nil
	case "not available":
		return apicontract.RunPatch{}, nil
	}
	return apicontract.RunPatch{Available: true, SHA256: head, Version: 1}, nil
}

func TestSavedPatchAdviceBoundsLongRunID(t *testing.T) {
	f := setup(t)
	r := f.seed(stepmodel.RunPassed)
	nextSnapshot(&r)
	r.ID = strings.Repeat("a", 120)
	r.Origin.AssistRequested, r.Origin.Assisted = true, true
	r.Assistance = model.AssistHistory{Count: 1, Patch: model.AssistPatch{State: "sealed", Digest: head, Size: 9, Version: 1}}
	f.store.native.SeedRun(r)
	f.holds.PatchFunc = func(context.Context, stateport.Run, apicontract.RunPatchArgs) (apicontract.RunPatch, error) {
		return apicontract.RunPatch{Available: true, SHA256: head, Version: 1}, nil
	}
	got, err := f.s.RunGet(t.Context(), caller(), viewQuery{ID: r.ID})
	if err != nil {
		t.Fatal(err)
	}
	requireNextAdvice(t, got.RunSummary, "oberth run list")
}

func TestSavedPatchPushAdviceRequiresOwnedReadablePatch(t *testing.T) {
	for _, mode := range []string{"readable", "expired", "missing checkpoint", "foreign"} {
		t.Run(mode, func(t *testing.T) {
			f := setup(t)
			a := caller()
			a.Scope = []string{":push", repository}
			f.store.Actors[a.Fingerprint] = a
			r := f.seed(stepmodel.RunPassed)
			nextSnapshot(&r)
			r.Origin.AssistRequested, r.Origin.Assisted = true, true
			r.Origin.Actor = a.Identity
			r.FinishedAt = new(f.c.Now())
			r.Assistance = model.AssistHistory{Count: 1, Patch: model.AssistPatch{State: "sealed", Digest: head, Size: 9, Version: 1}}
			want, reads := "git push oberth HEAD:refs/heads/<new-branch> -o oberth.run=1 # review; commit", 3
			switch mode {
			case "expired":
				want = "oberth log " + runID
			case "missing checkpoint":
				want = "oberth log " + runID
			case "foreign":
				r.Origin.Actor = "other"
				want, reads = "oberth log "+runID, 0
			}
			f.store.native.SeedRun(r)
			calls := 0
			f.holds.PatchFunc = func(context.Context, stateport.Run, apicontract.RunPatchArgs) (apicontract.RunPatch, error) {
				calls++
				return savedPatchAdviceReply(mode)
			}
			for _, v := range readNextViewsAs(t, f, r, a) {
				requireNextAdvice(t, v, want)
			}
			if calls != reads {
				t.Fatal("patch probe bypassed ownership or list scope", calls, reads)
			}
		})
	}
}
