package argojob_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/argojob"
	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	kexec "k8s.io/client-go/util/exec"
)

func reviewRaceFailures() map[string]error {
	return map[string]error{
		"exit137":     kexec.CodeExitError{Err: errors.New("command terminated with exit code 137"), Code: 137},
		"missingTask": apierrors.NewInternalError(errors.New("error executing command in container: failed to exec in container: failed to load task: no running task found: task task-id not found")),
	}
}

func TestReviewRunningProbeWithoutActionLogsErrorAfterGrace(t *testing.T) {
	failures := reviewRaceFailures()
	failures["exit143"] = kexec.CodeExitError{Err: errors.New("command terminated with exit code 143"), Code: 143}
	failures["ttrpcClosed"] = apierrors.NewInternalError(errors.New(`error executing command in container: failed to exec in container: failed to create exec "exec-id": ttrpc: closed`))
	failures["deletedState"] = apierrors.NewInternalError(errors.New(`error executing command in container: failed to exec in container: failed to create exec "exec-id": cannot exec in a deleted state`))
	for name, failure := range failures {
		t.Run(name, func(t *testing.T) {
			f := liveResume(t)
			now := compositionClock()
			f.config.Now = func() time.Time { return now }
			var logs bytes.Buffer
			f.config.Logger = slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
			e := newTestExecutor(t, f.config)
			compositionOK(t, e.ObserveHoldsForTest(t.Context(), f.request.Binding))
			transport := f.pods.ExecFunc
			f.pods.ExecFunc = func(context.Context, argojob.ExecRequest) error { return failure }
			reads := 0
			f.pods.GetFunc = func() (*core.Pod, error) {
				reads++
				return f.pods.Object.DeepCopy(), nil
			}
			logs.Reset()
			compositionOK(t, e.ObserveHoldsForTest(t.Context(), f.request.Binding))
			compositionOK(t, e.ObserveHoldsForTest(t.Context(), f.request.Binding))
			f.checkProbeErrorAfterEndGrace(t, e, &logs, &now)
			if reads == 0 || f.pods.Object.Status.ContainerStatuses[0].State.Running == nil || f.dispatches != 0 || f.writes != 0 {
				t.Fatal("probe must read Running without an action", reads, f.dispatches, f.writes)
			}
			// A successful probe clears the failure after its bounded ERROR.
			now = now.Add(16 * time.Second)
			f.pods.ExecFunc = transport
			logs.Reset()
			compositionOK(t, e.ObserveHoldsForTest(t.Context(), f.request.Binding))
			if strings.Contains(logs.String(), `"level":"ERROR"`) || strings.Contains(logs.String(), `"level":"WARN"`) {
				t.Fatal("recovery logged another failure", logs.String())
			}
		})
	}
}

func TestReviewActionRaceAfterOlderFailure(t *testing.T) {
	for _, action := range []string{"release", "resume", "cancel"} {
		for name, failure := range reviewRaceFailures() {
			t.Run(action+"/"+name, func(t *testing.T) {
				f := liveResume(t)
				now := compositionClock()
				f.config.Now = func() time.Time { return now }
				var logs bytes.Buffer
				f.config.Logger = slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
				e := newTestExecutor(t, f.config)
				compositionOK(t, e.ObserveHoldsForTest(t.Context(), f.request.Binding))
				transport := f.pods.ExecFunc
				// An older observation failed; a successful action does not refresh its receipt.
				f.pods.ExecFunc = func(context.Context, argojob.ExecRequest) error { return errors.New("stream reset by peer") }
				now = now.Add(time.Second)
				compositionOK(t, e.ObserveHoldsForTest(t.Context(), f.request.Binding))
				now = now.Add(16 * time.Second)
				f.pods.ExecFunc = transport
				recordProbeRaceAction(t, f, e, action)
				f.pods.ExecFunc = func(context.Context, argojob.ExecRequest) error { return failure }
				now = now.Add(time.Second)
				logs.Reset()
				compositionOK(t, e.ObserveHoldsForTest(t.Context(), f.request.Binding))
				checkProbeRaceLog(t, logs.String(), "DEBUG")
			})
		}
	}
}
