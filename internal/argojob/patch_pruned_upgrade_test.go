package argojob

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/model"
)

// Port of the delta review: a was pruned before the format index existed.
// Installing only b/c in the old schema must not make unchanged a unavailable.
func TestAssistPrunedCheckpointWithoutFormatIndex(t *testing.T) {
	for _, tc := range []struct {
		name    string
		format  assistpatch.PatchFormat
		changed bool
	}{
		{"released-whole/unchanged", assistpatch.PatchFormatWhole, false},
		{"released-whole/changed", assistpatch.PatchFormatWhole, true},
		{"preceding-unified/unchanged", assistpatch.PatchFormatUnified, false},
		{"preceding-unified/changed", assistpatch.PatchFormatUnified, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, a := prunedHistoricalCheckpoint(t, tc.format)
			if tc.changed {
				root := f.pods.owners[a.PodName].sourceRoot()
				if err := os.WriteFile(filepath.Join(root, "a"), []byte("unreviewed replacement\n"), 0644); err != nil {
					t.Fatal(err)
				}
			}
			checkOlderCycleRecapture(t, f, a, tc.changed)
		})
	}
}

func prunedHistoricalCheckpoint(t *testing.T, format assistpatch.PatchFormat) (*patchFixture, model.LiveHold) {
	t.Helper()
	f := newPatchFixture(t)
	f.e.config.PatchStore = assistpatch.NewCheckpoints(filepath.Join(t.TempDir(), "patches"))
	a := sealHistoricalCycle(t, f, historicalPatch{"a", "a", "durable fix\n", format})
	b := sealHistoricalCycle(t, f, historicalPatch{"b", "b", "second fix\n", format})
	c := sealHistoricalCycle(t, f, historicalPatch{"c", "b", "third fix\n", format})
	original := olderCycle(t, f, a)
	if _, err := f.e.config.PatchStore.Load(t.Context(), a.RunID, original.AfterDigest); err == nil {
		t.Fatal("original full record was not pruned")
	}
	installHistoricalCheckpoints(t, f, []model.LiveHold{b, c})
	f.e = newTestExecutor(t, f.e.config)
	run, err := f.runs.Run(t.Context(), a.RunID)
	if err != nil {
		t.Fatal(err)
	}
	page := assistpatch.Empty()
	if err := f.e.restorePatch(t.Context(), f.binding, run, &page); err != nil {
		t.Fatal("head recovery failed", err)
	}
	if page.Metadata.Version != 3 || page.PatchFormat != format {
		t.Fatal("head did not recover", page.Metadata, page.PatchFormat)
	}
	if _, ok := page.SealedFormats[original.AfterDigest]; ok {
		t.Fatal("pruned a still has a format index entry")
	}
	if _, err := f.e.config.PatchStore.Load(t.Context(), a.RunID, original.AfterDigest); err == nil {
		t.Fatal("old schema restored the pruned record")
	}
	t.Logf("valid pre-index disk: b/c only; pruned a version=%d; head version=%d; format=%d", original.Sequence, page.Metadata.Version, format)
	return f, a
}

func installHistoricalCheckpoints(t *testing.T, f *patchFixture, holds []model.LiveHold) {
	t.Helper()
	records := []map[string]json.RawMessage{}
	for _, h := range holds {
		cycle := olderCycle(t, f, h)
		rec, err := f.e.config.PatchStore.Load(t.Context(), h.RunID, cycle.AfterDigest)
		if err != nil {
			t.Fatal(err)
		}
		body, err := json.Marshal(rec)
		if err != nil {
			t.Fatal(err)
		}
		var raw map[string]json.RawMessage
		if err := json.Unmarshal(body, &raw); err != nil {
			t.Fatal(err)
		}
		delete(raw, "SealedFormats")
		records = append(records, raw)
	}
	body, err := json.Marshal(records)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(body, []byte("SealedFormats")) {
		t.Fatal("index still present")
	}
	directory := t.TempDir()
	if err := os.Chmod(directory, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(directory, assistpatch.CheckpointName(f.binding.RunID)), body, 0600); err != nil {
		t.Fatal(err)
	}
	f.e.config.PatchStore = assistpatch.NewCheckpoints(directory)
}

type historicalPatch struct {
	step, path, body string
	format           assistpatch.PatchFormat
}

func sealHistoricalCycle(t *testing.T, f *patchFixture, edit historicalPatch) model.LiveHold {
	step, path, body, format := edit.step, edit.path, edit.body, edit.format
	t.Helper()
	if step == "c" {
		run, err := f.runs.Run(t.Context(), f.binding.RunID)
		if err != nil {
			t.Fatal(err)
		}
		run.Admission.Plan.Entries = append(run.Admission.Plan.Entries, admissioncontract.PlanEntry{Path: step, Template: "leaf"})
		f.runs.SeedRun(run)
	}
	archive, manifest := f.deliver(t, step)
	h, root := f.hold(t, step, archive, manifest)
	if err := os.WriteFile(filepath.Join(root, path), []byte(body), 0644); err != nil {
		t.Fatal(err)
	}
	if format == assistpatch.PatchFormatUnified {
		if err := f.fold(t, h); err != nil {
			t.Fatal(err)
		}
		return h
	}
	return sealWholeHistoricalCycle(t, f, h)
}

func sealWholeHistoricalCycle(t *testing.T, f *patchFixture, h model.LiveHold) model.LiveHold {
	t.Helper()

	run, err := f.runs.Run(t.Context(), h.RunID)
	if err != nil {
		t.Fatal(err)
	}
	before := assistpatch.Empty()
	if err := f.e.restorePatch(t.Context(), f.binding, run, &before); err != nil {
		t.Fatal(err)
	}
	var capture assistpatch.Capture
	if err := f.e.patchRPC(t.Context(), h, "capture", &capture); err != nil {
		t.Fatal(err)
	}
	wanted := patchPaths(before.Overlay)
	for p := range capture.Changes {
		wanted[p] = true
	}
	base, err := f.e.patchBase(t.Context(), f.b, wanted)
	if err != nil {
		t.Fatal(err)
	}
	cycle := olderCycle(t, f, h)
	next, err := before.FoldForFormat(cycle.Sequence, capture, base, assistpatch.PatchFormatWhole)
	if err != nil {
		t.Fatal(err)
	}
	// The first historical fold must equal the immutable released fixture.
	if h.Step == "a" {
		_, patch := releasedPatchRecord(t)
		if !bytes.Equal(patch, next.Patch) {
			t.Fatal("fixture differs from released checkpoint bytes")
		}
	}

	w := &wf.Workflow{Spec: wf.WorkflowSpec{Templates: []wf.Template{{Name: "leaf"}}}, Status: wf.WorkflowStatus{Nodes: wf.Nodes{h.NodeID: {TemplateName: "leaf"}}}}
	q := HoldResumeRequest{Binding: f.binding, Hold: h}
	err = f.e.sealHeldPatch(t.Context(), q, cycle, heldPatchFold{before: before, next: next, source: patchFlight{run: run, workflow: w, captured: f.e.config.Now(), changed: !bytes.Equal(before.Patch, next.Patch), deliveries: f.e.patchDeliveries(t.Context(), h.RunID)}})
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func TestAssistPrunedCheckpointIntegrity(t *testing.T) {
	for _, tc := range []struct {
		name   string
		format assistpatch.PatchFormat
	}{
		{"released-whole", assistpatch.PatchFormatWhole},
		{"preceding-unified", assistpatch.PatchFormatUnified},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, change := range []string{"chain", "digest", "size", "recorded format", "unknown format"} {
				t.Run(change, func(t *testing.T) {
					checkPrunedCheckpointIdentity(t, tc.format, change)
				})
			}
		})
	}
}

func checkPrunedCheckpointIdentity(t *testing.T, format assistpatch.PatchFormat, change string) {
	t.Helper()
	f, h := prunedHistoricalCheckpoint(t, format)
	run, err := f.runs.Run(t.Context(), h.RunID)
	if err != nil {
		t.Fatal(err)
	}
	in := sealedCapture{cycle: olderCycle(t, f, h), head: assistpatch.Empty()}
	if err := f.e.restorePatch(t.Context(), f.binding, run, &in.head); err != nil {
		t.Fatal(err)
	}
	if err, _ := f.e.patchCall(t.Context(), h, holdPatchCall{op: "capture-result", id: "patch-capture", value: &in.capture}); err != nil {
		t.Fatal(err)
	}
	changeSealedIdentity(&in, change, format)
	if err := f.e.matchSealedCapture(t.Context(), HoldResumeRequest{Binding: f.binding, Hold: h}, run, in); err == nil {
		t.Fatal("sealed identity mismatch accepted", change)
	}
}

func changeSealedIdentity(in *sealedCapture, change string, format assistpatch.PatchFormat) {
	switch change {
	case "chain":
		in.cycle.AfterDigest = assistpatch.EmptyChain()
	case "digest":
		in.cycle.Patch.Digest = assistpatch.EmptyChain()
	case "size":
		in.cycle.Patch.Size++
	case "recorded format":
		in.head.SealedFormats = map[string]assistpatch.PatchFormat{in.cycle.AfterDigest: 1 - format}
	case "unknown format":
		in.head.SealedFormats = map[string]assistpatch.PatchFormat{in.cycle.AfterDigest: 99}
	}
}
