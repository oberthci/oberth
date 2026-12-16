package argojob_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/argojob/fake"
	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

func TestHoldProbeEndedContainerLogging(t *testing.T) {
	for _, tc := range []struct {
		name  string
		cause error
		ended bool
	}{
		{"ended main", errors.New(`container not found ("main")`), true},
		{"upgrade ended main", errors.New(`unable to upgrade connection: container not found ("main")`), true},
		{"wrapped ended main", fmt.Errorf("exec status: %w", errors.New(`container not found ("main")`)), true},
		{"completed success", errors.New("cannot exec into a container in a completed pod; current phase is Succeeded"), true},
		{"completed failure", errors.New("cannot exec into a container in a completed pod; current phase is Failed"), true},
		{"other container", errors.New(`container not found ("sidecar")`), false},
		{"transport", errors.New("stream reset by peer"), false},
		{"deadline", context.DeadlineExceeded, false},
		{"access denied", apierrors.NewForbidden(schema.GroupResource{Resource: "pods/exec"}, "fixture", errors.New("denied")), false},
		{"access denied with ended prose", apierrors.NewForbidden(schema.GroupResource{Resource: "pods/exec"}, "fixture", errors.New(`container not found ("main")`)), false},
		{"bad request ended main", apierrors.NewBadRequest(`container not found ("main")`), true},
		{"pod missing", apierrors.NewNotFound(schema.GroupResource{Resource: "pods"}, "fixture"), false},
		{"similar prose", errors.New(`access denied: container not found ("main")`), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := liveResume(t)
			var logs bytes.Buffer
			f.config.Logger = slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
			// The snapshot still has a running main when the probe reaches an
			// already-ended container. Its transport reply is the deciding fact.
			f.pods.ExecFunc = func(context.Context, argojob.ExecRequest) error { return tc.cause }
			e := newTestExecutor(t, f.config)
			compositionOK(t, e.ObserveHoldsForTest(t.Context(), f.request.Binding))
			want := `"level":"ERROR"`
			if tc.ended {
				want = `"level":"DEBUG"`
			}
			if strings.Count(logs.String(), `"level":`) != 1 || !strings.Contains(logs.String(), want) {
				t.Fatalf("probe end classification lost its level: %s", logs.String())
			}
			if !tc.ended && !strings.Contains(logs.String(), `"msg":"native observation failed"`) {
				t.Fatal("other probe failure lost its ERROR", logs.String())
			}
			r, err := f.config.Runs.Run(t.Context(), f.request.Binding.RunID)
			compositionOK(t, err)
			rows, err := e.LiveHolds(t.Context(), r)
			if err != nil || len(rows) != 1 || !rows[0].AvailabilityUnknown || rows[0].Actionable {
				t.Fatal("log classification changed observation or execution", rows, err)
			}
		})
	}
}

func TestHoldProbeEndFormsArriveDuringExec(t *testing.T) {
	for _, cause := range []error{
		apierrors.NewInternalError(errors.New("error executing command in container: failed to exec in container: failed to load task: no running task found: not found")),
		apierrors.NewInternalError(errors.New(`error executing command in container: failed to exec in container: failed to create exec "exec-id": task task-id not found`)),
		apierrors.NewInternalError(errors.New(`error executing command in container: failed to exec in container: failed to create exec "exec-id": cannot exec in a deleted state`)),
		context.DeadlineExceeded,
	} {
		t.Run(cause.Error(), func(t *testing.T) {
			f := liveResume(t)
			var logs bytes.Buffer
			f.config.Logger = slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
			cache := f.config.Cache.(*fake.Cache)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			f.pods.ExecFunc = func(context.Context, argojob.ExecRequest) error {
				// The candidate was running when discovery started. Native
				// termination arrives while its exec is in flight.
				endProbeMainContainers(cache.PodObjects)
				if errors.Is(cause, context.DeadlineExceeded) {
					cancel()
				}
				return cause
			}
			_ = newTestExecutor(t, f.config).ObserveHoldsForTest(ctx, f.request.Binding)
			if strings.Count(logs.String(), `"level":`) != 1 || !strings.Contains(logs.String(), `"level":"DEBUG"`) || strings.Contains(logs.String(), `\n`) {
				t.Fatal("ended exec did not produce one readable debug line", logs.String())
			}
			if f.dispatches != 0 || f.writes != 0 || f.pods.Deletes != 0 {
				t.Fatal("observation changed execution", f.dispatches, f.writes, f.pods.Deletes)
			}
		})
	}
}

func endProbeMainContainers(pods []*core.Pod) {
	for _, p := range pods {
		for i := range p.Status.ContainerStatuses {
			c := &p.Status.ContainerStatuses[i]
			if c.Name == "main" {
				c.State = core.ContainerState{Terminated: &core.ContainerStateTerminated{}}
			}
		}
	}
}
