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
	"github.com/oberthci/oberth/internal/stateport"
	statefake "github.com/oberthci/oberth/internal/stateport/fake"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	kexec "k8s.io/client-go/util/exec"
)

func TestHoldProbeActionRacesWithRunningPod(t *testing.T) {
	for _, action := range []string{"release", "resume", "cancel"} {
		for name, failure := range map[string]error{
			"exit 137":     kexec.CodeExitError{Err: errors.New("command terminated with exit code 137"), Code: 137},
			"missing task": apierrors.NewInternalError(errors.New("error executing command in container: failed to exec in container: failed to load task: no running task found: task task-id not found")),
			"stopped task": apierrors.NewInternalError(errors.New(`error executing command in container: failed to exec in container: failed to create exec "exec-id": cannot exec in a stopped state`)),
		} {
			t.Run(action+"/"+name, func(t *testing.T) {
				checkHoldProbeActionRace(t, action, failure)
			})
		}
	}
}

func checkHoldProbeActionRace(t *testing.T, action string, failure error) {
	t.Helper()
	f := liveResume(t)
	now := compositionClock()
	f.config.Now = func() time.Time { return now }
	var logs bytes.Buffer
	f.config.Logger = slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	e := newTestExecutor(t, f.config)
	compositionOK(t, e.ObserveHoldsForTest(t.Context(), f.request.Binding))
	recordProbeRaceAction(t, f, e, action)
	f.pods.ExecFunc = func(context.Context, argojob.ExecRequest) error { return failure }
	// Both the API and informer keep Running during the simulated kill.
	// Recorded action, not an observation timer, explains the ending attempt.
	for _, gap := range []time.Duration{time.Second, time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second} {
		now = now.Add(gap)
		logs.Reset()
		compositionOK(t, e.ObserveHoldsForTest(t.Context(), f.request.Binding))
		checkProbeRaceLog(t, logs.String(), "DEBUG")
	}
	if f.pods.Deletes != 0 || f.dispatches != boolInt(action == "resume") {
		t.Fatal("probe logging changed execution", f.pods.Deletes, f.dispatches)
	}
}

func recordProbeRaceAction(t *testing.T, f *liveResumeFixture, e *argojob.Executor, action string) {
	t.Helper()
	owner := f.config.Runs.(*statefake.Runs)
	r, err := owner.Run(t.Context(), f.request.Binding.RunID)
	compositionOK(t, err)
	switch action {
	case "resume":
		compositionOK(t, e.HoldResume(t.Context(), f.request))
	case "release":
		h := f.request.Hold
		q := stateport.HoldAction{RunID: r.ID, Step: h.Step, NodeID: h.NodeID, PodUID: h.PodUID, Kind: "cycle", Revision: r.Revision, Category: "other", Cycle: &stateport.AssistCycleChange{Operation: "abandon", NativeUID: f.request.Binding.Workflow.UID, Generation: h.Generation, RestartCount: h.RestartCount}}
		compositionOK(t, owner.Assist(t.Context(), stateport.Action{Actor: "operator"}, q))
		state, err := owner.HoldRelease(t.Context(), q)
		if err != nil || state != "pending" {
			t.Fatal("release intent missing", state, err)
		}
	case "cancel":
		_, err := owner.Cancel(t.Context(), stateport.Action{Actor: "operator"}, stateport.RunCancellation{ID: r.ID, Revision: r.Revision})
		compositionOK(t, err)
	}
}

func checkProbeRaceLog(t *testing.T, log, level string) {
	t.Helper()
	if strings.Count(log, `"level":`) != 1 || !strings.Contains(log, `"level":"`+level+`"`) {
		t.Fatalf("want one %s line, got %s", level, log)
	}
	// The ended-container deploy counter reads native observation failures.
	if strings.Contains(log, "native observation failed") != (level == "ERROR") {
		t.Fatal("probe race changed the observation failure counter", log)
	}
}

func TestHoldProbeRunningUnknownFailureLogsOnce(t *testing.T) {
	f := liveResume(t)
	var logs bytes.Buffer
	f.config.Logger = slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	f.pods.ExecFunc = func(context.Context, argojob.ExecRequest) error { return errors.New("stream reset by peer") }
	e := newTestExecutor(t, f.config)
	compositionOK(t, e.ObserveHoldsForTest(t.Context(), f.request.Binding))
	// An observation before the next probe is due reuses its failure receipt.
	compositionOK(t, e.ObserveHoldsForTest(t.Context(), f.request.Binding))
	checkProbeRaceLog(t, logs.String(), "ERROR")
}
