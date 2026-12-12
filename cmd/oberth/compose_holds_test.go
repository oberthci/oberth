//go:build linux

// These tests exercise the Linux server and Git receive path.

package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestRealCompositionDefaultAssistPassPromotes(t *testing.T) {
	t.Parallel()
	f := composeFixture(t, composeBinary(t))
	f.freshDataDirectory(t)
	f.git.Write(t, ".oberth/promotion.yaml", []byte("uplinks_may_promote: true\n"))
	f.prepareCommit(t)
	f.git.Write(t, "change.txt", []byte("tested assist offer\n"))
	f.git.CommitFileAt(t, "branch change", "2000-01-02T00:00:00Z")
	setHelperImage(t, f, "oberth.ci/oberth@sha256:"+strings.Repeat("b", 64))
	cancel, done := f.run(t)
	defer cancel()
	f.checkStarting(t, done)
	f.waitStarted(t, done)
	f.bindClient(t)
	output, err := f.pushResult(t, "refs/heads/assist-request", "-o", "oberth.run=1")
	if err != nil || strings.Contains(output, "assist is not available") {
		t.Fatal("enabled assist submission failed", err, output)
	}
	run := f.waitRun(t, func(r stateport.Run) bool { return r.Origin.WorkflowUID != "" })
	requireArmedAssistOffer(t, run)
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
	call, err := f.owners.service.PreparePromote(t.Context(), apicontract.Caller{Actor: f.joinedActor(t)}, apicontract.PromoteArgs{Repo: final.Repo, SHA: *final.CommitSHA})
	if err != nil {
		t.Fatal("green unused-assist pass refused promotion", err)
	}
	promoted, err := call(t.Context())
	if err != nil || promoted.TestedRunID != final.ID || promoted.RunID != final.ID {
		t.Fatal("default assist required another run", promoted, err)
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
