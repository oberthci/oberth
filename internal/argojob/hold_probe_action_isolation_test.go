package argojob_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/stateport"
	core "k8s.io/api/core/v1"
)

func TestHoldProbeRecordedActionStaysOnAttempt(t *testing.T) {
	for _, action := range []string{"release", "resume", "cancel"} {
		for _, state := range []string{"replacement", "restart"} {
			for name, failure := range reviewRaceFailures() {
				t.Run(action+"/"+state+"/"+name, func(t *testing.T) {
					f, e, logs, now := probeActionFixture(t)
					cache := f.config.Cache.(*fake.Cache)
					for i, p := range cache.PodObjects {
						cache.PodObjects[i] = p.DeepCopy()
					}
					recordProbeRaceAction(t, f, e, action)
					setResumeProbePodState(f.pods, state)
					f.pods.ExecFunc = func(context.Context, argojob.ExecRequest) error { return failure }
					*now = now.Add(30 * time.Second)
					logs.Reset()
					compositionOK(t, e.ObserveHoldsForTest(t.Context(), f.request.Binding))
					f.checkProbeErrorAfterEndGrace(t, e, logs, now)
				})
			}
		}
	}
}

func probeActionFixture(t *testing.T) (*liveResumeFixture, *argojob.Executor, *bytes.Buffer, *time.Time) {
	t.Helper()
	f := liveResume(t)
	e, logs, now := prepareProbeActionFixture(t, f)
	return f, e, logs, now
}

func prepareProbeActionFixture(t *testing.T, f *liveResumeFixture) (*argojob.Executor, *bytes.Buffer, *time.Time) {
	t.Helper()
	now := compositionClock()
	f.config.Now = func() time.Time { return now }
	logs := &bytes.Buffer{}
	f.config.Logger = slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	e := newTestExecutor(t, f.config)
	compositionOK(t, e.ObserveHoldsForTest(t.Context(), f.request.Binding))
	return e, logs, &now
}

func TestHoldProbeInspectionIsNotEndAction(t *testing.T) {
	for _, operation := range []string{"reserve", "pickup", "resume_refused", "exec"} {
		for name, failure := range reviewRaceFailures() {
			t.Run(operation+"/"+name, func(t *testing.T) {
				f, e, logs, now := probeActionFixture(t)
				r, err := f.config.Runs.Run(t.Context(), f.request.Binding.RunID)
				compositionOK(t, err)
				h := f.request.Hold
				q := stateport.HoldAction{RunID: r.ID, Revision: r.Revision, Step: h.Step, NodeID: h.NodeID, PodUID: h.PodUID, Kind: "cycle", Cycle: &stateport.AssistCycleChange{Operation: operation, NativeUID: r.Origin.NativeUID(), Generation: h.Generation}}
				if operation == "resume_refused" {
					q.Cycle.Operation = "reserve"
					compositionOK(t, f.config.Runs.Assist(t.Context(), stateport.Action{Actor: "operator"}, q))
					r, err = f.config.Runs.Run(t.Context(), r.ID)
					compositionOK(t, err)
					q.Revision, q.Cycle.Operation = r.Revision, operation
				}
				if operation == "exec" {
					q.Argv, q.TimeoutS = []string{"diagnose"}, 60
				}
				compositionOK(t, f.config.Runs.Assist(t.Context(), stateport.Action{Actor: "operator"}, q))
				f.pods.ExecFunc = func(context.Context, argojob.ExecRequest) error { return failure }
				*now = now.Add(time.Second)
				logs.Reset()
				compositionOK(t, e.ObserveHoldsForTest(t.Context(), f.request.Binding))
				f.checkProbeErrorAfterEndGrace(t, e, logs, now)
			})
		}
	}
}

func TestHoldProbePreviousResumeDoesNotQuietNextGeneration(t *testing.T) {
	for name, failure := range reviewRaceFailures() {
		t.Run(name, func(t *testing.T) {
			f, e, logs, now := probeActionFixture(t)
			recordProbeRaceAction(t, f, e, "resume")
			compositionOK(t, finishInstantDispatch(t, f, t.Context(), 7))
			f.pods.ExecFunc = func(_ context.Context, q argojob.ExecRequest) error {
				_, err := fmt.Fprintln(q.Err, `oberth-hold: {"t":"held","generation":2,"heldSince":"2000-01-01T00:00:00Z","offered_at":"2000-01-01T00:00:00Z","ttl":1200,"remaining_ms":60000}`)
				return err
			}
			compositionOK(t, e.ObserveHoldsForTest(t.Context(), f.request.Binding))
			f.pods.ExecFunc = func(context.Context, argojob.ExecRequest) error { return failure }
			*now = now.Add(time.Second)
			logs.Reset()
			compositionOK(t, e.ObserveHoldsForTest(t.Context(), f.request.Binding))
			f.checkProbeErrorAfterEndGrace(t, e, logs, now)
		})
	}
}

func TestHoldProbeActionWithWaitingMain(t *testing.T) {
	for _, action := range []string{"release", "resume", "cancel"} {
		for _, source := range []string{"informer", "api"} {
			for name, failure := range reviewRaceFailures() {
				t.Run(action+"/"+source+"/"+name, func(t *testing.T) {
					f, e, logs, now := probeActionFixture(t)
					cache := f.config.Cache.(*fake.Cache)
					for i, p := range cache.PodObjects {
						cache.PodObjects[i] = p.DeepCopy()
					}
					transport := f.pods.ExecFunc
					f.pods.ExecFunc = func(context.Context, argojob.ExecRequest) error { return errors.New("stream reset by peer") }
					*now = now.Add(time.Second)
					compositionOK(t, e.ObserveHoldsForTest(t.Context(), f.request.Binding))
					*now = now.Add(16 * time.Second)
					f.pods.ExecFunc = transport
					recordProbeRaceAction(t, f, e, action)
					f.pods.ExecFunc = func(context.Context, argojob.ExecRequest) error {
						p := f.pods.Object
						if source == "informer" {
							p = cache.PodObjects[0]
						}
						p.Status.ContainerStatuses[0].State = core.ContainerState{Waiting: &core.ContainerStateWaiting{}}
						return failure
					}
					*now = now.Add(time.Second)
					logs.Reset()
					compositionOK(t, e.ObserveHoldsForTest(t.Context(), f.request.Binding))
					checkProbeRaceLog(t, logs.String(), "DEBUG")
				})
			}
		}
	}
}
