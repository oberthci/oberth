//go:build linux

// These tests exercise the Linux server and Git receive path.

package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestRealCompositionAssistRequestArmsEligibleHold(t *testing.T) {
	t.Parallel()
	f := composeFixture(t, composeBinary(t))
	f.freshDataDirectory(t)
	f.prepareCommit(t)
	setHelperImage(t, f, "oberth.ci/oberth@sha256:"+strings.Repeat("b", 64))
	cancel, done := f.run(t)
	defer cancel()
	f.checkStarting(t, done)
	f.waitStarted(t, done)
	f.bindClient(t)
	output, err := f.pushResult(t, "refs/heads/assist-request", "-o", "oberth.run=1", "-o", "oberth.assist=1")
	if err != nil || strings.Contains(output, "assist is not available") {
		t.Fatal("enabled assist submission failed", err, output)
	}
	run := f.waitRun(t, func(r stateport.Run) bool { return r.Origin.WorkflowUID != "" })
	if !run.Origin.AssistRequested || run.Origin.HasAssistance() {
		t.Fatal("assist request was lost or prematurely counted", run.Origin)
	}
	if len(run.Admission.Plan.Entries) != 1 || !run.Admission.Plan.Entries[0].HoldArmed {
		t.Fatal("eligible assist request did not arm its hold", run.Admission.Plan)
	}
	holds, err := (heldRuns{f.owners.native}).List(t.Context(), run)
	if err != nil || len(holds) != 0 {
		t.Fatal("running step lists a live hold", holds, err)
	}
	f.deliverSource(t, run)
	f.finishNative(t, run)
	final := f.waitRun(t, func(r stateport.Run) bool { return r.Status == stepmodel.RunPassed })
	if !final.Origin.AssistRequested || final.Origin.HasAssistance() {
		t.Fatal("unused assist disqualified ordinary completion", final.Origin)
	}
	f.checkOnce(t)
}

func setHelperImage(t *testing.T, f *composedFixture, image string) {
	t.Helper()
	settings, err := decodeRuntime(f.config.Runtime)
	if err != nil {
		t.Fatal(err)
	}
	settings.HelperImage = image
	if f.config.Runtime, err = json.Marshal(settings); err != nil {
		t.Fatal(err)
	}
}
