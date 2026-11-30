package store

import (
	"context"
	"testing"

	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestNativeTimingInvalidPayloadDoesNotAcquireWriter(t *testing.T) {
	t.Parallel()
	s := testStore(t)
	r := timingRun(t, s, "invalid-timing")
	batch := stateport.NativeTimingBatch{RunID: r.ID, Workflow: stepmodel.NativeTiming{WorkflowUID: r.Origin.NativeUID(), Process: "p", Sequence: 1}, Details: []stateport.NativeDetail{{Digest: "invalid", Bytes: 1}}}
	want := s.SaveNativeTiming(t.Context(), batch)
	if want == nil {
		t.Fatal("invalid detail accepted")
	}
	s.writes <- struct{}{}
	defer func() { <-s.writes }()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if got := s.SaveNativeTiming(ctx, batch); got == nil || got.Error() != want.Error() {
		t.Fatal("invalid payload waited for database authority", got, want)
	}
}
