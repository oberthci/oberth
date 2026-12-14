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
			e := argojob.New(f.config)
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
