package argojob_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	statefake "github.com/oberthci/oberth/internal/stateport/fake"
)

// A completed native read can still retain Ready=true until the next readiness probe.
func TestReviewRound2RunningSiblingWithPendingReadinessUpdate(t *testing.T) {
	t.Run("stale-readiness", func(t *testing.T) { checkReviewRound2RunningSibling(t, true) })
	t.Run("updated-readiness-control", func(t *testing.T) { checkReviewRound2RunningSibling(t, false) })
}

func TestSiblingRerunAfterResumeAcceptance(t *testing.T) {
	f := liveResume(t)
	second := nativeHeldSiblings(t, f)
	first := f.request.Hold
	accepted := trackSiblingHelpers(f)
	e := argojob.New(f.config)
	f.before = func(ctx context.Context) error {
		f.before = nil
		f.request.Hold = second
		err := e.HoldResume(ctx, f.request)
		f.request.Hold = first
		return err
	}
	err := e.HoldResume(t.Context(), f.request)
	if err == nil || !accepted[second.PodName] || f.dispatches != 1 || f.writes != 2 || publicerr.Classify(err).Detail != "waiting: another step is still running" {
		t.Fatal("accepted sibling rerun escaped the final helper check", err, accepted, f.dispatches, f.writes)
	}
}

func trackSiblingHelpers(f *liveResumeFixture) map[string]bool {
	accepted := map[string]bool{}
	transport := f.pods.ExecFunc
	f.pods.ExecFunc = func(ctx context.Context, q argojob.ExecRequest) error {
		f.accepted = accepted[q.Pod]
		err := transport(ctx, q)
		accepted[q.Pod] = f.accepted
		return err
	}
	return accepted
}

func TestSiblingHelperStateSharedByHoldActions(t *testing.T) {
	f := liveResume(t)
	second := nativeHeldSiblings(t, f)
	first := f.request.Hold
	trackSiblingHelpers(f)
	e := argojob.New(f.config)
	f.request.Hold = second
	compositionOK(t, e.HoldResume(t.Context(), f.request))
	f.request.Hold = first
	rows, err := e.Holds(t.Context(), f.request.Binding)
	compositionOK(t, err)
	h := checkListedHold(t, rows, "waiting for another step")
	if h.Detail != "waiting: another step is still running" || !strings.Contains(h.Remedy, "retry resume") {
		t.Fatal("stale readiness hid the running sibling", h)
	}
	f.pods.ExecFunc = siblingInspectionTransport(f.pods.ExecFunc)
	execActionableHold(t, f, e)
	if err := e.HoldResume(t.Context(), f.request); err == nil || f.dispatches != 1 {
		t.Fatal("inspection bypassed the running sibling refusal", err, f.dispatches)
	}
	finishWaitSibling(t, f)
	compositionOK(t, e.HoldResume(t.Context(), f.request))
	if f.dispatches != 2 {
		t.Fatal("finished sibling blocked later explicit resume", f.dispatches)
	}
}

func siblingInspectionTransport(transport func(context.Context, argojob.ExecRequest) error) func(context.Context, argojob.ExecRequest) error {
	return func(ctx context.Context, q argojob.ExecRequest) error {
		if q.Command[1] == "exec" {
			generation, id := frameIdentity(q.Command)
			_, err := fmt.Fprintf(q.Err, "oberth-hold: {\"t\":\"exit\",\"code\":0,\"generation\":%d,\"operation_id\":%q}\n", generation, id)
			return err
		}
		return transport(ctx, q)
	}
}

func TestSiblingHoldStatusMustBeAvailable(t *testing.T) {
	for _, reply := range []struct {
		name, body string
		err        error
	}{
		{name: "unavailable", err: errors.New("helper unavailable")},
		{name: "malformed", body: "not a helper receipt\n"},
		{name: "closed", body: "oberth-hold: {\"t\":\"closed\",\"generation\":1}\n"},
	} {
		t.Run(reply.name, func(t *testing.T) {
			f := liveResume(t)
			second := nativeHeldSiblings(t, f)
			transport := f.pods.ExecFunc
			f.pods.ExecFunc = func(ctx context.Context, q argojob.ExecRequest) error {
				if q.Pod == second.PodName {
					if _, err := q.Err.Write([]byte(reply.body)); err != nil {
						return err
					}
					return reply.err
				}
				return transport(ctx, q)
			}
			e := argojob.New(f.config)
			rows, err := e.Holds(t.Context(), f.request.Binding)
			compositionOK(t, err)
			h := checkListedHold(t, rows, "run is still finishing")
			if h.Detail != "sibling hold status unavailable" || h.Remedy != model.HoldRetryRemedy {
				t.Fatal("unreadable sibling lost retry guidance", h)
			}
			if err := e.HoldResume(t.Context(), f.request); err == nil || f.writes != 0 || f.dispatches != 0 {
				t.Fatal("unreadable sibling crossed the acceptance fence", err, f.writes, f.dispatches)
			}
		})
	}
}

func TestArmedSiblingNeedsCurrentPod(t *testing.T) {
	f := liveResume(t)
	nativeHeldSiblings(t, f)
	// The native running node remains, but its Pod is absent from the live list.
	f.config.Pods = f.pods
	err := argojob.New(f.config).HoldResume(t.Context(), f.request)
	if err == nil || f.writes != 0 || f.dispatches != 0 || publicerr.Classify(err).Detail != "waiting: another step is still running" {
		t.Fatal("armed running node was treated as held without its Pod", err, f.writes, f.dispatches)
	}
}

func TestSiblingHoldReadHonorsContext(t *testing.T) {
	for _, mode := range []string{"cancel", "deadline"} {
		t.Run(mode, func(t *testing.T) {
			f := liveResume(t)
			second := nativeHeldSiblings(t, f)
			f.config.ObservationTimeout = 20 * time.Millisecond
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			transport := f.pods.ExecFunc
			f.pods.ExecFunc = func(ctx context.Context, q argojob.ExecRequest) error {
				if q.Pod == second.PodName {
					if mode == "cancel" {
						cancel()
					}
					<-ctx.Done()
					return ctx.Err()
				}
				return transport(ctx, q)
			}
			want := context.Canceled
			if mode == "deadline" {
				want = context.DeadlineExceeded
			}
			err := argojob.New(f.config).HoldResume(ctx, f.request)
			if !errors.Is(err, want) || f.writes != 0 || f.dispatches != 0 {
				t.Fatal("sibling status lost cancellation or its shared read budget", err, f.writes, f.dispatches)
			}
		})
	}
}

func TestDefaultHoldPausesForSiblingRerunBeforeReadinessUpdate(t *testing.T) {
	f := liveResume(t)
	second := nativeHeldSiblings(t, f)
	first := f.request.Hold
	owner := f.config.Runs.(*statefake.Runs)
	r, err := owner.Run(t.Context(), first.RunID)
	compositionOK(t, err)
	r.Origin.AssistDefault = true
	owner.SeedRun(r)
	heldTransport, advance := argojob.ClockedHoldTransport(t, first.PodUID)
	siblingTransport := f.pods.ExecFunc
	f.pods.ExecFunc = func(ctx context.Context, q argojob.ExecRequest) error {
		if q.Pod == first.PodName {
			return heldTransport(ctx, q)
		}
		return siblingTransport(ctx, q)
	}
	e := argojob.New(f.config)
	f.request.Hold = second
	compositionOK(t, e.HoldResume(t.Context(), f.request))
	f.request.Hold = first
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	observations := 0
	f.config.Reporter.(*reportSpy).HoldResultFunc = func(_ context.Context, h model.LiveHold) error {
		if h.NodeID != first.NodeID {
			return nil
		}
		observations++
		if h.Actionable || !h.TTLPaused || h.RemainingMS != 180000 || h.Detail != "waiting: another step is still running" {
			t.Error("stale sibling readiness prevented the default pause", h)
		}
		if observations == 1 {
			advance(6 * time.Second)
		} else {
			cancel()
		}
		return nil
	}
	err = e.Run(ctx)
	if !errors.Is(err, context.Canceled) || observations != 2 || f.dispatches != 1 || f.writes != 1 {
		t.Fatal("observer resumed work or failed to preserve the hold", err, observations, f.dispatches, f.writes)
	}
}
func checkReviewRound2RunningSibling(t *testing.T, stale bool) {
	f := liveResume(t)
	second := nativeHeldSiblings(t, f)
	first := f.request.Hold
	accepted := map[string]bool{}
	transport := f.pods.ExecFunc
	f.pods.ExecFunc = func(ctx context.Context, q argojob.ExecRequest) error {
		f.accepted = accepted[q.Pod]
		err := transport(ctx, q)
		accepted[q.Pod] = f.accepted
		return err
	}
	e := argojob.New(f.config)
	f.request.Hold = second
	compositionOK(t, e.HoldResume(t.Context(), f.request))
	if !accepted[second.PodName] || f.dispatches != 1 {
		t.Fatal("sibling was not dispatched", accepted, f.dispatches)
	}
	// Verify the sibling's current helper receipt is rerunning, while Pod Ready
	// has not yet been refreshed. No concurrent mutation or synthetic hook occurs.
	var status bytes.Buffer
	compositionOK(t, f.pods.ExecFunc(t.Context(), argojob.ExecRequest{Pod: second.PodName, Container: "main", Command: []string{"hold", "status", "--pod-uid", second.PodUID}, Err: &status}))
	if !strings.Contains(status.String(), `"t":"rerunning"`) {
		t.Fatal("fixture did not expose a currently running sibling", status.String())
	}
	t.Logf("sibling current receipt: %s", status.String())
	if !stale {
		f.config.Pods.(heldSiblings).second.Status.ContainerStatuses[0].Ready = false
	}
	f.request.Hold = first
	err := e.HoldResume(t.Context(), f.request)
	if err == nil || f.dispatches != 1 {
		t.Fatalf("resumed while sibling helper was rerunning and native readiness lagged: dispatches=%d err=%v", f.dispatches, err)
	}
}
