package argojob_test

import (
	"fmt"
	"reflect"
	"testing"

	"github.com/oberthci/oberth/internal/assistpatch"
	statefake "github.com/oberthci/oberth/internal/stateport/fake"
)

func TestRefusedReadsDoNotConsumeAssistCapacity(t *testing.T) {
	f, e := patchNative(t)
	runs := f.config.Runs.(*statefake.Runs)
	original, err := runs.Run(t.Context(), f.request.Binding.RunID)
	compositionOK(t, err)
	for i := 0; i < 256; i++ {
		r := original.Clone()
		r.ID, r.Origin.AssistRequested = fmt.Sprintf("ordinary-%d", i), false
		runs.SeedRun(r)
		stored, err := runs.Run(t.Context(), r.ID)
		compositionOK(t, err)
		before := runs.Audits()
		b := f.request.Binding
		b.RunID = r.ID
		if _, err := e.RunPatch(t.Context(), b, assistpatch.ReadRequest{}); err == nil {
			t.Fatal("ordinary read succeeded")
		}
		after, err := runs.Run(t.Context(), r.ID)
		compositionOK(t, err)
		if !reflect.DeepEqual(stored, after) || !reflect.DeepEqual(before, runs.Audits()) {
			t.Fatal("refused read changed run")
		}
	}
	page, err := e.RunPatch(t.Context(), f.request.Binding, assistpatch.ReadRequest{})
	if err != nil || page.Patch == "" {
		t.Fatalf("refused reads exhausted unrelated valid run: %v", err)
	}
}
