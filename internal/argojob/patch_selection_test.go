package argojob_test

import (
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/publicerr"
)

func TestPatchMissingSelectedHoldNamesCombinedRead(t *testing.T) {
	f, e := patchNative(t)
	_, err := e.RunPatch(t.Context(), f.request.Binding, assistpatch.ReadRequest{Step: "lint"})
	if err == nil {
		t.Fatal("non-held step unexpectedly selected")
	}
	p := publicerr.Classify(err)
	if p.ID != "assist_patch" || !strings.Contains(p.Remedy(), "without --step") || len(p.Reason()) > 80 || len(p.Remedy()) > 120 {
		t.Fatalf("selected-step refusal has no usable remedy: %q / %q", p.Reason(), p.Remedy())
	}
	got, err := e.RunPatch(t.Context(), f.request.Binding, assistpatch.ReadRequest{})
	if err != nil || !strings.Contains(got.Patch, "reviewable edit") {
		t.Fatal("recommended combined patch read failed", got, err)
	}
}
