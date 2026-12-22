package argojob

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/publicerr"
	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	kexec "k8s.io/client-go/util/exec"
	clockfake "k8s.io/utils/clock/testing"
)

const probeTaskMissing = "error executing command in container: failed to exec in container: failed to load task: no running task found: task <id> not found"

const probeExecTaskMissing = `error executing command in container: failed to exec in container: failed to create exec "exec-id": task task-id not found`
const probeTTRPCClosed = `error executing command in container: failed to exec in container: failed to create exec "exec-id": ttrpc: closed`

func ambiguousProbeErrors() []error {
	return []error{
		fmt.Errorf("remote probe: %w", kexec.CodeExitError{Err: errors.New("command terminated with exit code 137"), Code: 137}),
		fmt.Errorf("remote probe: %w", kexec.CodeExitError{Err: errors.New("command terminated with exit code 143"), Code: 143}),
		fmt.Errorf("remote probe: %w", apierrors.NewInternalError(errors.New(probeTaskMissing))),
		fmt.Errorf("remote probe: %w", apierrors.NewInternalError(errors.New(probeTTRPCClosed))),
		apierrors.NewInternalError(errors.New("ttrpc: closed")),
		apierrors.NewInternalError(errors.New("error executing command in container: failed to exec in container: failed to load task: ttrpc: closed")),
	}
}

func TestHoldProbeAmbiguousEndRequiresConsecutiveFailure(t *testing.T) {
	for i, failure := range ambiguousProbeErrors() {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			f := newAmbiguousProbe(t)
			f.probe(t, failure, "DEBUG")
			f.probe(t, failure, "ERROR")
			f.probe(t, nil, "")
			f.probe(t, failure, "DEBUG")
			f.probe(t, nil, "")
			f.probe(t, failure, "DEBUG")
		})
	}
}

func TestHoldProbeAmbiguousEndUsesSameCandidate(t *testing.T) {
	for _, change := range []string{"pod key", "restart key", "hold identity"} {
		t.Run(change, func(t *testing.T) {
			f := newAmbiguousProbe(t)
			failure := ambiguousProbeErrors()[0]
			f.probe(t, errors.New("stream reset by peer"), "ERROR")
			f.probe(t, failure, "ERROR")
			switch change {
			case "pod key":
				f.candidate.key.uid = "replacement"
				f.candidate.observation.hold.PodUID = "replacement"
			case "restart key":
				f.candidate.key.restart++
			case "hold identity":
				f.candidate.observation.hold.Step = "replacement"
			}
			f.probe(t, failure, "DEBUG")
			f.probe(t, failure, "ERROR")
		})
	}
}

func TestHoldProbeOtherFailuresRemainImmediateErrors(t *testing.T) {
	for _, failure := range []error{
		kexec.CodeExitError{Err: errors.New("probe failed"), Code: 1},
		kexec.CodeExitError{Err: errors.New("probe failed"), Code: 139},
		context.DeadlineExceeded,
		errors.New("stream reset by peer"),
		apierrors.NewNotFound(schema.GroupResource{Resource: "pods"}, "fixture"),
		apierrors.NewBadRequest(probeTaskMissing),
		apierrors.NewBadRequest(probeNoTaskID),
		apierrors.NewBadRequest(probeExecDeleted),
		apierrors.NewForbidden(schema.GroupResource{Resource: "pods/exec"}, "fixture", errors.New(probeExecDeleted)),
		apierrors.NewInternalError(errors.New("cannot exec in a deleted state")),
		apierrors.NewForbidden(schema.GroupResource{Resource: "pods/exec"}, "fixture", errors.New(probeNoTaskID)),
		apierrors.NewInternalError(errors.New("unrelated native failure")),
		apierrors.NewInternalError(errors.New("no running task found")),
		apierrors.NewInternalError(errors.New("failed to exec in container: failed to create exec permission denied")),
		apierrors.NewInternalError(errors.New("failed to exec in container: failed to create exec : task task-id not found")),
		apierrors.NewInternalError(errors.New("failed to exec in container: failed to create exec exec-id: task  not found")),
		apierrors.NewInternalError(errors.New("unrelated failure: ttrpc: closed")),
		apierrors.NewBadRequest(probeExecTaskMissing),
		apierrors.NewForbidden(schema.GroupResource{Resource: "pods/exec"}, "fixture", errors.New(probeTTRPCClosed)),
		publicerr.New(publicerr.Forbidden, "access denied", "Restore access.", ambiguousProbeErrors()[0]),
		apierrors.NewForbidden(schema.GroupResource{Resource: "pods/exec"}, "fixture", errors.New(probeTaskMissing)),
		apierrors.NewForbidden(schema.GroupResource{Resource: "pods/exec"}, "fixture", errors.New("command terminated with exit code 137")),
		apierrors.NewForbidden(schema.GroupResource{Resource: "pods/exec"}, "fixture", errors.New("command terminated with exit code 143")),
	} {
		t.Run(failure.Error(), func(t *testing.T) {
			f := newAmbiguousProbe(t)
			f.probe(t, failure, "ERROR")
		})
	}
}

func TestAmbiguousProbeEndOutsideProbeRemainsError(t *testing.T) {
	for _, failure := range append(ambiguousProbeErrors(), apierrors.NewInternalError(errors.New(probeNoTaskID)), apierrors.NewInternalError(errors.New(probeExecTaskMissing)), apierrors.NewInternalError(errors.New(probeExecDeleted)), context.DeadlineExceeded) {
		f := newAmbiguousProbe(t)
		f.e.logError(t.Context(), "run", failure)
		if !strings.Contains(f.logs.String(), `"level":"ERROR"`) {
			t.Fatal("generic observation logging was lowered", f.logs.String())
		}
	}
}

type ambiguousProbeFixture struct {
	e         *Executor
	clock     *clockfake.FakeClock
	candidate holdProbe
	failure   error
	logs      bytes.Buffer
}

func newAmbiguousProbe(t *testing.T) *ambiguousProbeFixture {
	t.Helper()
	f := &ambiguousProbeFixture{clock: clockfake.NewFakeClock(time.Unix(100, 0)), candidate: reviewProbe(0, true)}
	pods := &reviewProbePods{Pods: unavailableProbeFacts{}, exec: func(_ context.Context, q ExecRequest) error {
		if f.failure != nil {
			return f.failure
		}
		_, err := fmt.Fprintln(q.Err, `oberth-hold: {"t":"held","generation":1,"heldSince":"2026-01-01T00:00:00Z","offered_at":"2026-01-01T00:00:00Z","ttl":1200,"remaining_ms":60000}`)
		return err
	}}
	f.e = reviewProbeExecutor(t, pods, f.clock.Now)
	f.e.config.Logger = slog.New(slog.NewJSONHandler(&f.logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	return f
}

func (f *ambiguousProbeFixture) probe(t *testing.T, failure error, want string) {
	t.Helper()
	f.probeAfter(t, failure, want, holdDiscoveryInterval)
}

func (f *ambiguousProbeFixture) probeAfter(t *testing.T, failure error, want string, delay time.Duration) {
	t.Helper()
	f.failure = failure
	f.logs.Reset()
	// Advance a logical clock past every existing discovery/backoff interval;
	// this tests receipt ordering, not a new polling or timing promise.
	f.clock.Step(delay)
	f.e.discoverHold(t.Context(), t.Context(), f.candidate)
	memo := f.e.holdObservations[f.candidate.key]
	if (memo.probeError == nil) != (failure == nil) || failure != nil && !errors.Is(memo.probeError, failure) {
		t.Fatal("logging changed the probe result", memo.probeError, failure)
	}
	if want == "" {
		if f.logs.Len() != 0 {
			t.Fatal("successful probe gained a failure log", f.logs.String())
		}
		return
	}
	var entry map[string]any
	if err := json.Unmarshal(bytes.TrimSpace(f.logs.Bytes()), &entry); err != nil || entry["level"] != want {
		t.Fatalf("probe level: want %s, got %s (%v)", want, f.logs.String(), err)
	}
	if want == "ERROR" && !strings.Contains(f.logs.String(), reasonObserve) {
		t.Fatal("failure lost its existing observation message", f.logs.String())
	}
}

func TestHoldProbeEndGraceIsBoundedAndDoesNotSlide(t *testing.T) {
	for i, failure := range append(ambiguousProbeErrors(), errors.New(probeExecTaskMissing)) {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			f := newAmbiguousProbe(t)
			f.probeAfter(t, errors.New("stream reset by peer"), "ERROR", 0)
			for _, delay := range []time.Duration{time.Second, 2 * time.Second, 4 * time.Second} {
				f.probeAfter(t, failure, "DEBUG", delay)
			}
			f.probeAfter(t, failure, "ERROR", 8*time.Second)
			f.probe(t, nil, "")
			f.probeAfter(t, failure, "DEBUG", time.Second)
		})
	}
}

type unavailableProbeFacts struct{ Pods }

func (unavailableProbeFacts) Get(context.Context, string, meta.GetOptions) (*core.Pod, error) {
	return nil, errors.New("native pod state unavailable")
}
