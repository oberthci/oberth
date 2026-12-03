package argojob_test

import (
	"context"
	"testing"

	"github.com/oberthci/oberth/internal/argojob"
)

func TestBusyResumeRefusalDoesNotCountIntervention(t *testing.T) {
	f := liveResume(t)
	second := nativeHeldSiblings(t, f)
	first := f.request.Hold
	accepted := trackSiblingHelpers(f)
	e := argojob.New(f.config)
	transport := f.pods.ExecFunc
	refused := false
	f.pods.ExecFunc = func(ctx context.Context, q argojob.ExecRequest) error {
		if !refused && f.writes == 1 && q.Pod == first.PodName && len(q.Command) == 4 {
			refused = true
			f.request.Hold = second
			err := e.HoldResume(ctx, f.request)
			f.request.Hold = first
			checkBusyHoldResume(t, err)
		}
		return transport(ctx, q)
	}
	if err := e.HoldResume(t.Context(), f.request); err != nil {
		t.Fatal(err)
	}
	r, err := f.config.Runs.Run(t.Context(), first.RunID)
	if err != nil || !refused || r.Assistance.Count != 1 || len(r.Assistance.Cycles) != 1 || f.dispatches != 1 || accepted[second.PodName] {
		t.Fatal("refused resume recorded an intervention", r.Assistance, f.dispatches, err)
	}
}
