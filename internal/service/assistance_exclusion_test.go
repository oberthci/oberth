package service_test

import (
	"encoding/json"
	"errors"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stepmodel"
	"strings"
	"testing"
)

func TestAssistanceExclusionDetailAndPromotion(t *testing.T) {
	for _, reason := range []string{"held", "hold expired", "pod replaced", "hold state unknown", "resumed", ""} {
		t.Run(reason, func(t *testing.T) { checkAssistanceExclusionDetailAndPromotion(t, reason) })
	}
}

func checkAssistanceExclusionDetailAndPromotion(t *testing.T, reason string) {
	t.Helper()
	f := setup(t)
	r := f.seed(stepmodel.RunPassed)
	r.Origin.AssistRequested = true
	r.Origin.HoldExcluded = reason != ""
	r.Origin.AssistanceExclusion = model.AssistanceExclusion{Reason: reason, Step: "build"}
	if reason == "" {
		r.Origin.AssistanceExclusion = model.AssistanceExclusion{}
	}
	f.store.native.SeedRun(r)
	// Dispatch the real registered binding, then decode its output into a fresh value.
	call, err := f.s.Bindings().RunGet.Handler.Prepare(t.Context(), apicontract.Caller{Actor: caller()}, apicontract.RunGetArgs{ID: r.ID})
	if err != nil {
		t.Fatal(err)
	}
	got, err := call(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	var fresh apicontract.RunRecord
	wantHeader := terminalHeaderExpectation(r.Origin.AssistanceExclusion)
	if err = json.Unmarshal(raw, &fresh); err != nil || fresh.AssistanceExclusion != r.Origin.AssistanceExclusion || fresh.AssistanceHeader != wantHeader {
		t.Fatal("detail lost exclusion", fresh, err)
	}
	page, err := f.s.RunList(t.Context(), caller(), viewQuery{Repo: repository, Limit: 10})
	if err != nil || len(page.Runs) != 1 || page.Runs[0].AssistanceExclusion.Reason != "" || page.Runs[0].AssistanceHeader.Reason != "" {
		t.Fatal("list gained exclusion", page, err)
	}
	checkAssistancePromotion(t, f, reason)
}

func checkAssistancePromotion(t *testing.T, f *fixture, reason string) {
	t.Helper()
	_, err := f.s.PreparePromote(t.Context(), workerCaller(), apicontract.PromoteArgs{Repo: repository, SHA: head})
	if reason == "" {
		if err != nil {
			t.Fatal("unused request lost evidence", err)
		}
		return
	}
	var refusal *publicerr.Error
	if !errors.As(err, &refusal) || !strings.Contains(refusal.Detail, reason) || !strings.Contains(refusal.Detail, "build") || publicerr.CheckMessage(refusal.Reason(), 40) != nil || publicerr.CheckMessage(refusal.Remedy(), 120) != nil {
		t.Fatal("promotion lost matching cause", err)
	}
}

func TestAssistanceExclusionOnlyForAssistance(t *testing.T) {
	f := setup(t)
	r := f.seed(stepmodel.RunPassed)
	r.Origin.AssistanceExclusion = model.AssistanceExclusion{Reason: model.AssistanceHeld, Step: "build"}
	f.store.native.SeedRun(r)
	got, err := f.s.RunGet(t.Context(), caller(), viewQuery{ID: r.ID})
	if err != nil || got.AssistanceExclusion.Reason != "" {
		t.Fatal("ordinary evidence exposed assistance cause", got, err)
	}
}

func TestAssistanceExclusionPromotionUsesBlockingBuild(t *testing.T) {
	f := setup(t)
	r := f.seed(stepmodel.RunPassed)
	r.Origin.HoldExcluded = true
	r.Origin.AssistanceExclusion = model.AssistanceExclusion{Reason: model.AssistancePodReplaced, Step: "build"}
	f.store.native.SeedRun(r)
	stored, err := f.store.Run(t.Context(), r.ID)
	if err != nil {
		t.Fatal(err)
	}
	optional := stored.Clone()
	optional.ID, optional.Sequence, optional.Origin.RequestedFile = resumedID, stored.Sequence+1, "smoke.yaml"
	optional.Origin.HoldExcluded = false
	optional.Origin.AssistanceExclusion = model.AssistanceExclusion{}
	f.store.native.SeedRun(optional)
	selected, err := f.store.RunByCommit(t.Context(), []string{repository}, head)
	if err != nil || selected.ID != optional.ID {
		t.Fatal("fixture did not select the newer optional run", selected.ID, err)
	}
	_, err = f.s.PreparePromote(t.Context(), workerCaller(), apicontract.PromoteArgs{Repo: repository, SHA: head})
	var refusal *publicerr.Error
	if !errors.As(err, &refusal) || !strings.Contains(refusal.Detail, model.AssistancePodReplaced) {
		t.Fatal("refusal named selected optional run instead of blocking build", err)
	}
}

func TestAssistanceExclusionPromotionStepBounds(t *testing.T) {
	for _, reason := range []string{"held", "hold expired", "pod replaced", "hold state unknown", "resumed"} {
		for _, step := range []string{"build", "", strings.Repeat("界", 100), "build. test"} {
			t.Run(reason+"/"+step, func(t *testing.T) { checkPromotionStepBounds(t, reason, step) })
		}
	}
}

func checkPromotionStepBounds(t *testing.T, reason, step string) {
	t.Helper()
	defer func() {
		if problem := recover(); problem != nil {
			t.Fatalf("promotion diagnostic violated public bounds: %v", problem)
		}
	}()
	f := setup(t)
	r := f.seed(stepmodel.RunPassed)
	r.Origin.HoldExcluded = true
	r.Origin.AssistanceExclusion = model.AssistanceExclusion{Reason: reason, Step: step}
	f.store.native.SeedRun(r)
	_, err := f.s.PreparePromote(t.Context(), workerCaller(), apicontract.PromoteArgs{Repo: repository, SHA: head})
	var refusal *publicerr.Error
	label := step
	if label == "" {
		label = "root command"
	}
	if !errors.As(err, &refusal) {
		t.Fatal("missing promotion refusal", err)
	}
	if publicerr.CheckMessage(refusal.Reason(), 40) != nil || publicerr.CheckMessage(refusal.Remedy(), 120) != nil || !strings.Contains(refusal.Detail, reason) || !strings.Contains(refusal.Detail, "Step: "+label) || !strings.Contains(refusal.Detail, "Next: run_rerun") {
		t.Fatal("promotion lost cause, exact step or message bounds", refusal)
	}
}

func terminalHeaderExpectation(cause model.AssistanceExclusion) model.AssistanceExclusion {
	if cause.Reason == model.AssistanceHeld {
		return model.AssistanceExclusion{}
	}
	return cause
}
