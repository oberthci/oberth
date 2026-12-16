package argojob_test

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	statefake "github.com/oberthci/oberth/internal/stateport/fake"
)

func TestPatchAdviceWithUnchangedHeldStep(t *testing.T) {
	f, _ := patchNative(t)
	capture := assistpatch.Capture{Changes: map[string]assistpatch.Change{"review.txt": {File: assistpatch.File{Data: []byte("reviewable edit\n")}}}}
	s, err := assistpatch.Empty().Fold(1, capture, nil, nil)
	compositionOK(t, err)
	m := s.Manifest(f.request.Binding.RunID, f.request.Binding.Revision.Commit, f.request.Binding.Workflow.UID, "earlier-pod")
	f.config.PatchStore = assistpatch.NewCheckpoints(filepath.Join(t.TempDir(), "checkpoints"))
	compositionOK(t, f.config.PatchStore.Save(t.Context(), "", assistpatch.Recovery{Manifest: m, Files: s.Overlay, CheckedDigest: s.Metadata.Digest, ExportParts: map[string]assistpatch.ExportPart{"earlier": {Files: s.Overlay, CheckedDigest: s.Metadata.Digest}}}))
	runs := f.config.Runs.(*statefake.Runs)
	r, err := runs.Run(t.Context(), f.request.Binding.RunID)
	compositionOK(t, err)
	r.Assistance.Patch = s.Metadata
	r.Assistance.Cycles = append(r.Assistance.Cycles, model.AssistCycle{RunID: r.ID, Step: "earlier", NodeID: "earlier-node", PodUID: m.PodUID, NativeUID: m.NativeUID, Sequence: 1, Generation: 1, Outcome: "passed", Patch: s.Metadata, BeforeDigest: assistpatch.EmptyChain(), AfterDigest: m.Chain})
	runs.SeedRun(r)
	transport := f.pods.ExecFunc
	f.pods.ExecFunc = func(ctx context.Context, q argojob.ExecRequest) error {
		if q.Command[1] != "preview" {
			return transport(ctx, q)
		}
		if err := json.NewEncoder(q.Out).Encode(assistpatch.Capture{}); err != nil {
			return err
		}
		_, err := fmt.Fprint(q.Err, "oberth-hold: {\"t\":\"exit\",\"generation\":1,\"operation_id\":\"patch-preview\"}\n")
		return err
	}
	e := newTestExecutor(t, f.config)
	_, err = e.RunPatch(t.Context(), f.request.Binding, assistpatch.ReadRequest{Step: f.request.Hold.Step})
	if err == nil || !strings.Contains(err.Error(), "step has no patch contribution") {
		t.Fatal("fixture did not reproduce unchanged held step", err)
	}
	_, err = e.RunPatch(t.Context(), f.request.Binding, assistpatch.ReadRequest{Step: "earlier"})
	if err == nil || publicerr.Classify(err).Remedy() != "Read the combined patch: oberth run patch <run>." {
		t.Fatal("advice selected a non-contributing held step", err)
	}
	patchAdviceWorks(t, f, e, true)
}

func TestPatchMissingSelectedHoldNamesCombinedRead(t *testing.T) {
	for _, held := range []bool{true, false} {
		t.Run(map[bool]string{true: "held", false: "none"}[held], func(t *testing.T) {
			f, e := patchNative(t)
			want := "Read the combined patch: oberth run patch <run>."
			if !held {
				f.config.Cache.(*fake.Cache).PodObjects = nil
				want = "No step is held now; read the patch after the run ends: oberth run patch <run>."
			}
			_, err := e.RunPatch(t.Context(), f.request.Binding, assistpatch.ReadRequest{Step: "lint"})
			if err == nil {
				t.Fatal("non-held step unexpectedly selected")
			}
			p := publicerr.Classify(err)
			if p.ID != "assist_patch" || p.Remedy() != want || len(p.Reason()) > 80 || len(p.Remedy()) > 120 {
				t.Fatalf("selected-step refusal has no usable remedy: %q / %q", p.Reason(), p.Remedy())
			}
			patchAdviceWorks(t, f, e, held)
		})
	}
}

func TestPatchRunningWithoutHoldNamesTerminalRead(t *testing.T) {
	f, e := patchNative(t)
	f.config.Cache.(*fake.Cache).PodObjects = nil
	page, err := e.RunPatch(t.Context(), f.request.Binding, assistpatch.ReadRequest{})
	p := publicerr.Classify(err)
	if err == nil || page.Patch != "" || p.Reason() != "Patch is readable after the run ends." || p.Remedy() != "Read the patch after the run ends: oberth run patch <run>." || strings.ContainsAny(err.Error(), "\r\n") {
		t.Fatal("running patch read needs a truthful next step", page, err)
	}
	if f.writes != 0 || f.dispatches != 0 {
		t.Fatal("patch read changed execution", f.writes, f.dispatches)
	}
}

func TestPatchMissingSelectionWithMultipleHoldsNamesList(t *testing.T) {
	f, _ := patchNative(t)
	nativeHeldSiblings(t, f)
	cache := f.config.Cache.(*fake.Cache)
	cache.PodObjects = append(cache.PodObjects, f.config.Pods.(heldSiblings).second)
	e := newTestExecutor(t, f.config)
	_, err := e.RunPatch(t.Context(), f.request.Binding, assistpatch.ReadRequest{Step: "finished"})
	if err == nil || publicerr.Classify(err).Remedy() != "List held steps: oberth run hold list <run>." {
		t.Fatal("ambiguous hold selection promised a combined read", err)
	}
	rows, err := e.Holds(t.Context(), f.request.Binding)
	if err != nil || len(rows) != 2 {
		t.Fatal("recommended hold list failed", rows, err)
	}
}

// The advised combined read answers; a live run without holds refuses every read.
func patchAdviceWorks(t *testing.T, f *liveResumeFixture, e *argojob.Executor, held bool) {
	t.Helper()
	if !held {
		if _, err := e.RunPatch(t.Context(), f.request.Binding, assistpatch.ReadRequest{}); err == nil {
			t.Fatal("live run without holds unexpectedly readable")
		}
		return
	}
	got, err := e.RunPatch(t.Context(), f.request.Binding, assistpatch.ReadRequest{})
	if err != nil || !strings.Contains(got.Patch, "reviewable edit") {
		t.Fatal("recommended held-step read failed", got, err)
	}
}
