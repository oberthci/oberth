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
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	kexec "k8s.io/client-go/util/exec"
)

func reviewRaceFailures() map[string]error {
	return map[string]error{
		"exit137":     kexec.CodeExitError{Err: errors.New("command terminated with exit code 137"), Code: 137},
		"missingTask": apierrors.NewInternalError(errors.New("error executing command in container: failed to exec in container: failed to load task: no running task found: task task-id not found")),
	}
}

func TestReviewRunningProbeWithoutActionLogsError(t *testing.T) {
	for name, failure := range reviewRaceFailures() {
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
			logs.Reset()
			compositionOK(t, e.ObserveHoldsForTest(t.Context(), f.request.Binding))
			compositionOK(t, e.ObserveHoldsForTest(t.Context(), f.request.Binding))
			checkProbeRaceLog(t, logs.String(), "ERROR")
			// A successful next probe clears failedSince, so the real failure is never logged later.
			now = now.Add(time.Second)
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
