package service_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestFinalAssistPatchDigestMatchesRead(t *testing.T) {
	f := heldFixture(t)
	body := "--- a/file\n+++ b/file\n@@ -1 +1 @@\n-old\n+reviewed\n"
	hash := sha256.Sum256([]byte(body))
	digest := hex.EncodeToString(hash[:])
	r, err := f.store.Run(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	r.Status, r.Origin.Assisted = stepmodel.RunPassed, true
	r.Assistance = model.AssistHistory{Count: 1, Steps: []string{"build"},
		Patch: model.AssistPatch{State: "sealed", Digest: digest, Size: int64(len(body)), Version: 1}}
	f.store.native.SeedRun(r)
	f.holds.PatchFunc = func(context.Context, stateport.Run, apicontract.RunPatchArgs) (apicontract.RunPatch, error) {
		return apicontract.RunPatch{BaseCommit: head, SHA256: digest, Patch: body,
			Bytes: int64(len(body)), Version: 1, Available: true, Complete: true}, nil
	}
	read, err := f.s.PrepareRunPatch(t.Context(), workerCaller(), apicontract.RunPatchArgs{ID: runID})
	patch, err := execute(t.Context(), read, err)
	if err != nil || patch.SHA256 != digest || patch.Patch != body || !patch.Complete {
		t.Fatal("complete retained patch", patch, err)
	}
	get, err := f.s.PrepareRunGet(t.Context(), workerCaller(), apicontract.RunGetArgs{ID: runID})
	record, err := execute(t.Context(), get, err)
	if err != nil {
		t.Fatal(err)
	}
	assertFinalPatchDigest(t, "get", record.RunSummary, patch.SHA256)
	list, err := f.s.Service.PrepareRunList(t.Context(), workerCaller(), apicontract.RunListArgs{})
	page, err := execute(t.Context(), list, err)
	if err != nil || len(page.Runs) != 1 {
		t.Fatal("run list", page, err)
	}
	assertFinalPatchDigest(t, "list", page.Runs[0].RunSummary, patch.SHA256)
	wait, err := f.s.PrepareRunWait(t.Context(), workerCaller(), apicontract.RunWaitArgs{ID: runID})
	finished, err := execute(t.Context(), wait, err)
	if err != nil || finished.Run == nil {
		t.Fatal("finished wait", finished, err)
	}
	assertFinalPatchDigest(t, "wait", *finished.Run, patch.SHA256)
}

func assertFinalPatchDigest(t *testing.T, surface string, run stepmodel.RunSummary, digest string) {
	t.Helper()
	if run.AssistPatch == nil || run.AssistPatch.PatchDigest != digest {
		t.Fatalf("%s: final patch digest differs from retained read: %+v", surface, run.AssistPatch)
	}
	raw, err := json.Marshal(run)
	if err != nil {
		t.Fatal(err)
	}
	var wire struct {
		Patch map[string]json.RawMessage `json:"assist_patch"`
	}
	if err := json.Unmarshal(raw, &wire); err != nil {
		t.Fatal(err)
	}
	var got string
	if err := json.Unmarshal(wire.Patch["patch_digest"], &got); err != nil || got != digest {
		t.Fatalf("%s: final patch_digest missing or changed: %s (%v)", surface, raw, err)
	}
	if _, alias := wire.Patch["sha256"]; alias {
		t.Fatalf("%s: obsolete final sha256 alias retained", surface)
	}
}
