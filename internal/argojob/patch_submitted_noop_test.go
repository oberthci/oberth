package argojob

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/model"
)

func TestSealedSubmissionWithoutSourceDelta(t *testing.T) {
	f := newPatchFixture(t)
	r, err := f.runs.Run(t.Context(), f.binding.RunID)
	if err != nil {
		t.Fatal(err)
	}
	capture := assistpatch.Capture{Changes: map[string]assistpatch.Change{"b": {Before: assistpatch.File{Data: []byte("C b\n")}.Stamp(), File: assistpatch.File{Data: []byte("local edit\n")}}}}
	next, err := f.e.composeHeldPatch(t.Context(), r, assistpatch.Empty(), heldCapture{sequence: 1, capture: capture})
	if err != nil {
		t.Fatal(err)
	}
	h := model.LiveHold{HeldNotice: model.HeldNotice{RunID: r.ID, NodeID: "a", PodUID: "uid-a", Generation: 1}, PodName: "a"}
	f.recordManifest(t, h, "manifest")
	f.e.config.Pods = sealedPreviewPods{Pods: f.pods, capture: capture}
	q := HoldResumeRequest{Binding: f.binding, Hold: h, Patch: "diff --git a/a b/a\n--- a/a\n+++ b/a\n@@ -1 +1 @@\n-C a\n+C a\n"}
	cycle := model.AssistCycle{Sequence: 1, BeforeDigest: assistpatch.EmptyChain(), AfterDigest: next.Chain, Patch: next.Metadata}
	if err := f.e.matchSubmittedCapture(t.Context(), q, r, sealedCapture{cycle: cycle, head: next}); err != nil {
		t.Fatal("identical no-op contribution could not reuse independent sealed edit", err)
	}
}

type sealedPreviewPods struct {
	Pods
	capture assistpatch.Capture
}

func (p sealedPreviewPods) Exec(_ context.Context, q ExecRequest) error {
	if q.Command[1] != "preview" {
		return fmt.Errorf("unexpected operation")
	}
	if err := json.NewEncoder(q.Out).Encode(p.capture); err != nil {
		return err
	}
	_, err := fmt.Fprintln(q.Err, `oberth-hold: {"t":"exit","generation":1,"operation_id":"patch-preview"}`)
	return err
}
