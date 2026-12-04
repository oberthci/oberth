package argojob_test

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/runlog"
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

func TestAcceptedResumeRefusalStillCountsIntervention(t *testing.T) {
	for _, point := range []string{"operation receipt", "final readiness", "patch", "log"} {
		t.Run(point, func(t *testing.T) {
			f := acceptedResumeFixture(t, point)
			refused := point == "log"
			f.pods.ExecFunc = acceptedResumeRefusal(f, point, &refused)
			if err := argojob.New(f.config).HoldResume(t.Context(), f.request); err == nil {
				t.Fatal("post-acceptance failure was acknowledged")
			}
			r, err := f.config.Runs.Run(t.Context(), f.request.Binding.RunID)
			compositionOK(t, err)
			if !refused || f.dispatches != 0 || f.writes != 1 || r.Assistance.Count != 1 || len(r.Assistance.Cycles) != 1 {
				t.Fatal("accepted intent lost its intervention", refused, f.dispatches, f.writes, r.Assistance)
			}
		})
	}
}

func acceptedResumeFixture(t *testing.T, point string) *liveResumeFixture {
	t.Helper()
	if point == "patch" {
		f, _ := patchNative(t)
		return f
	}
	f := liveResume(t)
	if point == "log" {
		logs, err := runlog.Open(t.Context(), t.TempDir(), 64<<10)
		compositionOK(t, err)
		compositionOK(t, logs.Close())
		f.config.Logs = logs
	}
	return f
}

func acceptedResumeRefusal(f *liveResumeFixture, point string, refused *bool) func(context.Context, argojob.ExecRequest) error {
	transport := f.pods.ExecFunc
	return func(ctx context.Context, q argojob.ExecRequest) error {
		if f.writes == 0 {
			return transport(ctx, q)
		}
		switch {
		case point == "operation receipt" && q.Command[1] == "status" && len(q.Command) > 4,
			point == "final readiness" && len(q.Command) == 4:
			*refused = true
			return errors.New("status unavailable after acceptance")
		case point == "patch" && q.Command[1] == "capture":
			*refused = true
			_, err := fmt.Fprintln(q.Err, `oberth-hold: {"t":"refused","reason":"patch includes binary files"}`)
			return err
		}
		return transport(ctx, q)
	}
}
