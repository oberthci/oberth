package argojob_test

import (
	"context"
	"errors"
	"testing"

	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
)

// These interleavings reproduce the review's final-scan and reply-delivery races.
func TestReviewRound3OverlappingFinalSiblingChecks(t *testing.T) {
	for _, point := range []string{"before-status-reply", "after-status-reply"} {
		t.Run(point, func(t *testing.T) { checkOverlappingNativeResume(t, point) })
	}
}
func TestReviewRound3SiblingStartsDuringFinalScan(t *testing.T) {
	for _, point := range []string{"before-sibling-read-control", "during-later-sibling-read"} {
		t.Run(point, func(t *testing.T) { checkOverlappingNativeResume(t, point) })
	}
}
func TestHoldResumeDispatchKeepsReservation(t *testing.T) {
	checkOverlappingNativeResume(t, "dispatch-pending")
}
func checkOverlappingNativeResume(t *testing.T, point string) {
	t.Helper()
	f := liveResume(t)
	second := nativeHeldSiblings(t, f)
	third := nativeHeldSibling(t, f, "z-last")
	first := f.request.Hold
	accepted := trackSiblingHelpers(f)
	transport := f.pods.ExecFunc
	e := newTestExecutor(t, f.config)
	trigger, op := second.PodName, "status"
	switch point {
	case "during-later-sibling-read":
		trigger = third.PodName
	case "dispatch-pending":
		trigger, op = first.PodName, "rerun"
	}
	interleaved := false
	f.pods.ExecFunc = func(ctx context.Context, q argojob.ExecRequest) error {
		if interleaved || f.writes != 1 || q.Pod != trigger || q.Command[1] != op {
			return transport(ctx, q)
		}
		interleaved = true
		var replyErr error
		if point == "after-status-reply" {
			replyErr = transport(ctx, q)
		}
		f.request.Hold = second
		err := e.HoldResume(ctx, f.request)
		f.request.Hold = first
		checkBusyHoldResume(t, err)
		if point == "after-status-reply" {
			return replyErr
		}
		return transport(ctx, q)
	}
	err := e.HoldResume(t.Context(), f.request)
	if err != nil || !interleaved {
		t.Fatal("did not complete the overlapping final check", err, interleaved)
	}
	t.Logf("accepted=%d dispatches=%d second-running=%v", f.writes, f.dispatches, accepted[second.PodName])
	checkSingleNativeDispatch(t, f, accepted, second.PodName)
}

func checkSingleNativeDispatch(t *testing.T, f *liveResumeFixture, accepted map[string]bool, secondPod string) {
	t.Helper()
	if f.dispatches != 1 || f.writes != 1 || !accepted[f.request.Hold.PodName] || accepted[secondPod] {
		t.Fatal("overlapping explicit resumes dispatched two siblings", f.dispatches, f.writes, accepted)
	}
}

func checkBusyHoldResume(t *testing.T, err error) {
	t.Helper()
	p := publicerr.Classify(err)
	if err == nil || p.Detail != "another resume is in progress" || p.Remedy() != model.HoldRetryRemedy {
		t.Fatal("competing resume did not refuse immediately with retry guidance", err)
	}
}

func TestHoldResumeFinalCheckReleasesReservation(t *testing.T) {
	for _, failure := range []string{"unavailable", "canceled"} {
		t.Run(failure, func(t *testing.T) {
			f := liveResume(t)
			transport := f.pods.ExecFunc
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			failed := false
			f.pods.ExecFunc = func(ctx context.Context, q argojob.ExecRequest) error {
				if f.writes == 1 && len(q.Command) == 4 {
					failed = true
					if failure == "canceled" {
						cancel()
						return ctx.Err()
					}
					return errors.New("status unavailable")
				}
				return transport(ctx, q)
			}
			e := newTestExecutor(t, f.config)
			if err := e.HoldResume(ctx, f.request); err == nil || !failed || f.dispatches != 0 {
				t.Fatal("final check did not refuse before dispatch", err, failed, f.dispatches)
			}
			f.pods.ExecFunc = transport
			if err := e.HoldResume(t.Context(), f.request); err != nil || f.dispatches != 1 {
				t.Fatal("failed final check retained the run reservation", err, f.dispatches)
			}
		})
	}
}
