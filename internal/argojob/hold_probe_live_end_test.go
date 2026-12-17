package argojob_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/argojob/fake"
	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	kexec "k8s.io/client-go/util/exec"
)

func TestHoldProbeExit137OnResumeBeforeGenerationObserved(t *testing.T) {
	f := liveResume(t)
	now := compositionClock()
	f.config.Now = func() time.Time { return now }
	var logs bytes.Buffer
	f.config.Logger = slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	cache := f.config.Cache.(*fake.Cache)
	cache.PodObjects[0] = cache.PodObjects[0].DeepCopy()
	e := newTestExecutor(t, f.config)
	// The explicit action can discover and resume the helper before the
	// observer has a successful generation receipt of its own.
	compositionOK(t, e.HoldResume(t.Context(), f.request))
	f.pods.ExecFunc = func(context.Context, argojob.ExecRequest) error {
		return kexec.CodeExitError{Err: errors.New("command terminated with exit code 137"), Code: 137}
	}
	logs.Reset()
	compositionOK(t, e.ObserveHoldsForTest(t.Context(), f.request.Binding))
	checkProbeRaceLog(t, logs.String(), "DEBUG")
	// Neither native read knew the end at the first failure. The following
	// observation confirms it without extending discovery or replaying resume.
	f.pods.Object.Status.ContainerStatuses[0].State = core.ContainerState{Terminated: &core.ContainerStateTerminated{}}
	now = now.Add(16 * time.Second)
	logs.Reset()
	compositionOK(t, e.ObserveHoldsForTest(t.Context(), f.request.Binding))
	checkProbeRaceLog(t, logs.String(), "DEBUG")
	if f.dispatches != 1 || f.writes != 1 || f.pods.Deletes != 0 {
		t.Fatal("end classification changed resume execution", f.dispatches, f.writes, f.pods.Deletes)
	}
}

func TestHoldProbeNormalRunEndBeforePodStateArrives(t *testing.T) {
	for name, failure := range map[string]error{
		"create exec": apierrors.NewInternalError(errors.New(`error executing command in container: failed to exec in container: failed to create exec "exec-id": task task-id not found`)),
		"load task":   apierrors.NewInternalError(errors.New("error executing command in container: failed to exec in container: failed to load task: no running task found: not found")),
	} {
		t.Run(name, func(t *testing.T) {
			f := liveResume(t)
			now := compositionClock()
			f.config.Now = func() time.Time { return now }
			var logs bytes.Buffer
			f.config.Logger = slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
			cache := f.config.Cache.(*fake.Cache)
			cache.PodObjects[0] = cache.PodObjects[0].DeepCopy()
			f.pods.ExecFunc = func(context.Context, argojob.ExecRequest) error { return kexec.CodeExitError{Code: 122} }
			e := newTestExecutor(t, f.config)
			compositionOK(t, e.ObserveHoldsForTest(t.Context(), f.request.Binding))
			// No hold and no operator action: a successful command also ends
			// between status exec and the next Pod status update.
			now = now.Add(16 * time.Second)
			f.pods.ExecFunc = func(context.Context, argojob.ExecRequest) error { return failure }
			logs.Reset()
			compositionOK(t, e.ObserveHoldsForTest(t.Context(), f.request.Binding))
			checkProbeRaceLog(t, logs.String(), "DEBUG")
			f.pods.Object.Status.ContainerStatuses[0].State = core.ContainerState{Terminated: &core.ContainerStateTerminated{}}
			now = now.Add(16 * time.Second)
			logs.Reset()
			compositionOK(t, e.ObserveHoldsForTest(t.Context(), f.request.Binding))
			checkProbeRaceLog(t, logs.String(), "DEBUG")
			if f.dispatches != 0 || f.writes != 0 || f.pods.Deletes != 0 {
				t.Fatal("normal run probe changed execution")
			}
		})
	}
}

func (f *liveResumeFixture) checkProbeErrorAfterEndGrace(t *testing.T, e *argojob.Executor, logs *bytes.Buffer, now *time.Time) {
	t.Helper()
	checkProbeRaceLog(t, logs.String(), "DEBUG")
	// An unconfirmed first end does not turn a lasting failure into success.
	for range 2 {
		*now = now.Add(16 * time.Second)
		logs.Reset()
		compositionOK(t, e.ObserveHoldsForTest(t.Context(), f.request.Binding))
		checkProbeRaceLog(t, logs.String(), "ERROR")
	}
}
