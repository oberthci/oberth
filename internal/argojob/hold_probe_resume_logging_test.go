package argojob_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/argojob/fake"
	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"
	kexec "k8s.io/client-go/util/exec"
)

func TestHoldProbeEndingThreeSecondsAfterResume(t *testing.T) {
	for i, failure := range []error{
		apierrors.NewInternalError(errors.New(`error executing command in container: failed to exec in container: failed to create exec "exec-id": task task-id not found`)),
		apierrors.NewInternalError(errors.New(`error executing command in container: failed to exec in container: failed to load task: no running task found: task task-id not found`)),
		apierrors.NewInternalError(errors.New(`error executing command in container: failed to exec in container: failed to create exec "exec-id": cannot exec in a deleted state`)),
		apierrors.NewInternalError(errors.New(`error executing command in container: failed to exec in container: failed to create exec "exec-id": ttrpc: closed`)),
		kexec.CodeExitError{Err: errors.New("command terminated with exit code 137"), Code: 137},
		kexec.CodeExitError{Err: errors.New("command terminated with exit code 143"), Code: 143},
	} {
		for _, state := range []string{"running", "ended", "gone", "replacement", "restart", "unavailable"} {
			t.Run(fmt.Sprintf("form%d/%s", i, state), func(t *testing.T) {
				checkProbeAfterResume(t, failure, state)
			})
		}
	}
}

func checkProbeAfterResume(t *testing.T, failure error, state string) {
	t.Helper()
	f := liveResume(t)
	now := compositionClock()
	f.config.Now = func() time.Time { return now }
	var logs bytes.Buffer
	f.config.Logger = slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	cache := f.config.Cache.(*fake.Cache)
	for i, p := range cache.PodObjects {
		cache.PodObjects[i] = p.DeepCopy()
	}
	e := newTestExecutor(t, f.config)
	compositionOK(t, e.ObserveHoldsForTest(t.Context(), f.request.Binding))
	compositionOK(t, e.HoldResume(t.Context(), f.request))
	// The reported live failure was 3s after resume; keep the informer stale.
	setResumeProbePodState(f.pods, state)
	f.pods.ExecFunc = func(context.Context, argojob.ExecRequest) error { return errors.New("stream reset by peer") }
	now = now.Add(2 * time.Second)
	compositionOK(t, e.ObserveHoldsForTest(t.Context(), f.request.Binding))
	switch state {
	case "replacement", "restart", "unavailable":
		// Unrelated attempts and unavailable native facts must still report
		// a lasting fault after the bounded end grace has elapsed.
		now = now.Add(16 * time.Second)
	}
	f.pods.ExecFunc = func(context.Context, argojob.ExecRequest) error { return failure }
	for _, after := range []time.Duration{time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second} {
		now = now.Add(after)
		logs.Reset()
		compositionOK(t, e.ObserveHoldsForTest(t.Context(), f.request.Binding))
		want := `"level":"ERROR"`
		if state == "ended" || state == "gone" || state == "running" {
			want = `"level":"DEBUG"`
		}
		if strings.Count(logs.String(), `"level":`) != 1 || !strings.Contains(logs.String(), want) {
			t.Fatalf("after resume %s: want %s, got %s", now.Sub(compositionClock()), want, logs.String())
		}
	}
	if f.dispatches != 1 || f.writes != 1 || f.pods.Deletes != 0 {
		t.Fatal("probe logging changed resume", f.dispatches, f.writes, f.pods.Deletes)
	}
}

func setResumeProbePodState(pods *fake.Pods, state string) {
	switch state {
	case "ended", "replacement", "restart":
		pods.Object.Status.ContainerStatuses[0].State = core.ContainerState{Terminated: &core.ContainerStateTerminated{}}
		switch state {
		case "replacement":
			pods.Object.UID = "replacement"
		case "restart":
			pods.Object.Status.ContainerStatuses[0].RestartCount++
		}
	case "gone":
		pods.GetFunc = func() (*core.Pod, error) {
			return nil, apierrors.NewNotFound(schema.GroupResource{Resource: "pods"}, "fixture")
		}
	case "unavailable":
		pods.GetFunc = func() (*core.Pod, error) { return nil, errors.New("native pod state unavailable") }
	}
}
