package service_test

import (
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/logcontract"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestVolumeWaitSurvivesRunningProgressAndPublicReads(t *testing.T) {
	f := setup(t)
	r := f.seed(stepmodel.RunRunning)
	const reason = "small: CPU 4>2 allocatable"
	d := &stepmodel.NativeDiagnostic{Source: "pod", Cause: "node", Constraints: []string{"volume", "cpu"}, VolumeCapacity: []stepmodel.VolumeCapacity{{Node: "small", Resource: "cpu", Request: "4", Allocatable: "2"}}}
	step := stepmodel.RunStep{Path: "build", Status: stepmodel.StepQueued, DisplayReason: reason, Detail: "opaque-SENTINEL", Diagnostic: d}
	_, r.DisplayReason = stepmodel.Progress(r.Status, "", []stepmodel.RunStep{step}, "")
	r.Detail, r.Diagnostic = step.Detail, d.Clone()
	f.store.native.SeedRun(r)
	f.store.native.SeedSteps(r.ID, []stepmodel.RunStep{step})
	got, err := f.s.RunGet(t.Context(), caller(), viewQuery{ID: r.ID})
	if err != nil || len(got.Steps) != 1 {
		t.Fatal(err, len(got.Steps))
	}
	meta := service.NativeLogMeta(step, logcontract.Meta{})
	projected := service.NativeLogMeta(got.Steps[0], logcontract.Meta{})
	if projected.Reason != reason || projected.Detail != meta.Detail {
		t.Fatal("log projection lost the verified pin", projected)
	}
	if got.DisplayReason != reason || got.Steps[0].DisplayReason != reason || meta.Reason != reason {
		t.Fatal("volume wait lost", got.DisplayReason, got.Steps[0].DisplayReason, meta.Reason)
	}
	assertVolumeWaitDetail(t, got.Detail, got.Steps[0].Detail, meta.Detail)
	d.VolumeCapacity[0].Node = "small\nprivate-SENTINEL"
	if meta := service.NativeLogMeta(step, logcontract.Meta{}); meta.Reason != "" || strings.Contains(meta.Detail, "SENTINEL") {
		t.Fatal("unverified volume data disclosed", meta)
	}
	if r.Diagnostic.VolumeCapacity[0].Node != "small" {
		t.Fatal("cloned wait aliases node facts")
	}
}

func assertVolumeWaitDetail(t *testing.T, details ...string) {
	t.Helper()
	for _, detail := range details {
		if !strings.Contains(detail, "Volume pinned to node small: cpu request 4 exceeds allocatable 2.") || strings.Contains(detail, "SENTINEL") {
			t.Fatal(detail)
		}
	}
}
