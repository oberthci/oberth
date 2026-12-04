package argojob_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestReviewSuccessfulSlowObservationKeepsTTL(t *testing.T) {
	for _, delay := range []time.Duration{4 * time.Second, 6 * time.Second, 30 * time.Second, 4 * time.Minute} {
		t.Run(delay.String(), func(t *testing.T) { checkSlowHoldObservation(t, delay) })
	}
}

func checkSlowHoldObservation(t *testing.T, delay time.Duration) {
	t.Helper()
	f, _ := waitObservationFixture(t, "default")
	transport, advance := argojob.ClockedHoldTransport(t, f.request.Hold.PodUID)
	queries := 0
	f.pods.ExecFunc = func(ctx context.Context, q argojob.ExecRequest) error {
		if q.Command[1] == "status" {
			queries++
			if queries == 2 {
				advance(delay)
			}
		}
		return transport(ctx, q)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	var first int64
	observations := 0
	f.config.Reporter.(*reportSpy).HoldResultFunc = func(_ context.Context, h model.LiveHold) error {
		if h.NodeID != f.request.Hold.NodeID || h.State != "held" {
			return nil
		}
		observations++
		if observations == 1 {
			first = h.RemainingMS
		} else {
			t.Logf("successful query latency=%s; first=%dms next=%dms paused=%v; blocker=%q", delay, first, h.RemainingMS, h.TTLPaused, h.Detail)
			if h.RemainingMS != first {
				t.Errorf("running sibling consumed TTL during successful observation: lost %dms", first-h.RemainingMS)
			}
			cancel()
		}
		return nil
	}
	err := argojob.New(f.config).Run(ctx)
	if !errors.Is(err, context.Canceled) || observations != 2 || f.dispatches != 0 {
		t.Fatal("fixture did not complete two observations", err, observations, f.dispatches)
	}
}

func TestReviewRunningSiblingBeforeDispatch(t *testing.T) {
	f := liveResume(t)
	nativeHeldSiblings(t, f)
	// The sibling is initially held, so native eligibility can pass.
	sibling := f.config.Pods.(heldSiblings).second
	f.before = func(context.Context) error {
		// Model a separate explicit resume after eligibility, before dispatch.
		sibling.Status.ContainerStatuses = nil
		return nil
	}
	err := argojob.New(f.config).HoldResume(t.Context(), f.request)
	if f.dispatches != 0 || err == nil || publicerr.Classify(err).Detail != "waiting: another step is still running" {
		t.Fatalf("dispatched while sibling was running: dispatches=%d err=%v", f.dispatches, err)
	}
	f.before = nil
	finishWaitSibling(t, f)
	compositionOK(t, argojob.New(f.config).HoldResume(t.Context(), f.request))
	if f.dispatches != 1 {
		t.Fatal("explicit resume after sibling completion did not dispatch once", f.dispatches)
	}
}

func TestDefaultHoldSerialObservationKeepsTTL(t *testing.T) {
	f, _ := waitObservationFixture(t, "default")
	nativeHeldSibling(t, f, "ahead")
	cache := f.config.Cache.(*fake.Cache)
	cache.PodObjects = append(cache.PodObjects, f.config.Pods.(heldSiblings).additional[0])
	// Discovery now batches each sibling once per observation. Put the slow
	// sibling first and double its delay to retain 480s of serial contention.
	transport, advance := argojob.ClockedHoldTransport(t, f.request.Hold.PodUID)
	otherTransport := actionableTransport(f, 1)
	pauses, competingReads, observations := 0, 0, 0
	f.pods.ExecFunc = serialHoldTransport(transport, otherTransport, func() {
		if observations > 0 {
			competingReads++
			advance(60 * time.Second)
		}
	}, func() { pauses++ })
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	f.config.Reporter.(*reportSpy).HoldResultFunc = func(_ context.Context, h model.LiveHold) error {
		if h.NodeID != f.request.Hold.NodeID || h.State != "held" {
			return nil
		}
		observations++
		if h.RemainingMS != 180000 || !h.TTLPaused {
			t.Error("serial observer contention consumed the paused TTL", h)
		}
		if observations == 9 {
			cancel()
		}
		return nil
	}
	err := argojob.New(f.config).Run(ctx)
	if !errors.Is(err, context.Canceled) || observations != 9 || competingReads != 8 || pauses != 1 || f.dispatches != 0 {
		t.Fatal("serial observation or transition-only clock update failed", err, observations, competingReads, pauses, f.dispatches)
	}
	t.Log("eight competing reads consumed 480s of logical time; held TTL remains 180000ms; one pause command")
}

func TestDefaultHoldPauseTracksChangedEligibility(t *testing.T) {
	for _, change := range []string{"sibling finished", "native deadline", "changed spec", "missing receipt", "pending sibling"} {
		t.Run(change, func(t *testing.T) { checkChangedHoldEligibility(t, change) })
	}
}

func checkChangedHoldEligibility(t *testing.T, change string) {
	t.Helper()
	f, _ := waitObservationFixture(t, "default")
	transport, advance := argojob.ClockedHoldTransport(t, f.request.Hold.PodUID)
	f.pods.ExecFunc = transport
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	observations := 0
	f.config.Reporter.(*reportSpy).HoldResultFunc = func(reportCtx context.Context, h model.LiveHold) error {
		if h.NodeID != f.request.Hold.NodeID || h.State != "held" {
			return nil
		}
		observations++
		if observations == 1 {
			if !h.TTLPaused {
				t.Error("fixture never paused", h)
			}
			advance(4 * time.Minute)
			changePausedHold(reportCtx, t, f, change)
		} else {
			remaining := int64(180000)
			if change == "native deadline" {
				remaining = 0
			}
			if h.TTLPaused != (change == "pending sibling") || h.RemainingMS != remaining || h.Actionable != (change == "sibling finished") {
				t.Error("changed eligibility lost the pause policy or bypassed native safety", h)
			}
			cancel()
		}
		return nil
	}
	err := argojob.New(f.config).Run(ctx)
	if !errors.Is(err, context.Canceled) || observations != 2 || f.dispatches != 0 {
		t.Fatal("changed eligibility fixture did not finish", err, observations, f.dispatches)
	}
}

func changePausedHold(ctx context.Context, t *testing.T, f *liveResumeFixture, change string) {
	t.Helper()
	switch change {
	case "sibling finished":
		finishWaitSibling(t, f)
	case "native deadline":
		f.pods.Object.Spec.ActiveDeadlineSeconds = new(int64(0))
		f.pods.Object.Status.StartTime = new(meta.NewTime(compositionClock()))
	case "pending sibling":
		f.config.Pods.(heldSiblings).second.Status.Phase = core.PodPending
	default:
		changeHoldEligibility(ctx, t, f, change)
	}
}

func serialHoldTransport(held, other func(context.Context, argojob.ExecRequest) error, competingRead, pause func()) func(context.Context, argojob.ExecRequest) error {
	return func(ctx context.Context, q argojob.ExecRequest) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if q.Pod == "pod-ahead" {
			if q.Command[1] == "status" {
				competingRead()
			}
			return other(ctx, q)
		}
		if q.Command[1] == "pause" {
			pause()
		}
		return held(ctx, q)
	}
}
