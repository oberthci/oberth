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
	"testing/synctest"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/nativebinding"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	clockfake "k8s.io/utils/clock/testing"
)

type loggingNative struct {
	*reviewR2Native
	timeout bool
	calls   int
}

func (n *loggingNative) Get(ctx context.Context, name string, opts meta.GetOptions) (*wf.Workflow, error) {
	n.calls++
	if n.timeout {
		<-ctx.Done()
		return nil, fmt.Errorf("read %d: %w", n.calls, ctx.Err())
	}
	return n.reviewR2Native.Get(ctx, name, opts)
}

func loggingTrial(t *testing.T) (*Executor, *tracking, *loggingNative, *bytes.Buffer) {
	t.Helper()
	e, tr, native, _ := reviewR2Executor(t, &reviewR2Reporter{})
	t.Cleanup(e.collector.queue.ShutDown)
	native.w.Status.Phase = wf.WorkflowRunning
	n := native.w.Status.Nodes["n"]
	n.Phase = wf.NodeRunning
	native.w.Status.Nodes["n"] = n
	reader := &loggingNative{reviewR2Native: native, timeout: true}
	output := &bytes.Buffer{}
	e.config.Workflows = reader
	e.config.ObservationTimeout = time.Second
	e.config.Now = clockfake.NewFakeClock(time.Unix(100, 0)).Now
	e.config.Logger = slog.New(slog.NewJSONHandler(output, nil))
	return e, tr, reader, output
}

func TestNativeReadTimeoutLogsWarningAndRecovery(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		e, tr, native, output := loggingTrial(t)
		e.process(t.Context(), tr.binding.Workflow.Name)
		assertLogLevels(t, output, "WARN")
		if e.queue.NumRequeues(tr.binding.Workflow.Name) != 1 || tr.refusals != 0 {
			t.Fatal("read timeout changed retry accounting")
		}
		native.timeout = false
		native.w.Status.Phase = wf.WorkflowSucceeded
		n := native.w.Status.Nodes["n"]
		n.Phase = wf.NodeSucceeded
		native.w.Status.Nodes["n"] = n
		e.process(t.Context(), tr.binding.Workflow.Name)
		e.process(t.Context(), tr.binding.Workflow.Name)
		assertLogLevels(t, output, "WARN", "INFO")
		if !tr.completed || e.queue.NumRequeues(tr.binding.Workflow.Name) != 0 || tr.lastError != "" {
			t.Fatal("successful read did not reset the existing retry state")
		}
	})
}

func TestRepeatedNativeReadTimeoutLogsOnceUntilRecovery(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		e, tr, native, output := loggingTrial(t)
		for i := range 6 {
			e.process(t.Context(), tr.binding.Workflow.Name)
			e.logObservation(t.Context(), tr, &nativeReadError{fmt.Errorf("snapshot %d: %w", i, context.DeadlineExceeded)})
		}
		assertLogLevels(t, output, "WARN")
		if native.calls != 6 || tr.refusals != 0 || e.queue.NumRequeues(tr.binding.Workflow.Name) != 6 {
			t.Fatal("suppressed warning suppressed native reads or changed backoff")
		}
		native.timeout = false
		e.process(t.Context(), tr.binding.Workflow.Name)
		native.timeout = true
		e.process(t.Context(), tr.binding.Workflow.Name)
		assertLogLevels(t, output, "WARN", "INFO", "WARN")
	})
}

func TestNativeReadTimeoutUntilCollectionGiveUpLogsOneError(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		e, tr, _, output := loggingTrial(t)
		for range 3 {
			e.process(t.Context(), tr.binding.Workflow.Name)
		}
		assertLogLevels(t, output, "WARN")
		// A terminal run is recovered into the independent collection owner.
		// Keep its native reads timing out until the existing collection bound.
		f := newDeadlineTrial(t, "missing-store-config")
		f.executor.config.Logger = e.config.Logger
		f.executor.config.ObservationTimeout = time.Second
		reader := &loggingNative{reviewR2Native: e.config.Workflows.(*loggingNative).reviewR2Native, timeout: true}
		workflows := f.executor.config.Workflows
		f.executor.config.Workflows = reader
		f.executor.config.Cache = reader
		f.executor.track(tr.binding, tr.plan, trackingSeed{completed: true, archiveOnly: true})
		collection := f.executor.tracked[f.name]
		collection.collectionUntil = f.clock.Now().Add(time.Minute)
		for range observationAttempts + 1 {
			f.executor.process(t.Context(), f.name)
		}
		if reader.calls != observationAttempts {
			t.Fatal("collection did not retry the real native timeout", reader.calls)
		}
		// Native cleanup is available at expiry, but the missing store cannot
		// manufacture complete evidence after all those read timeouts.
		f.executor.config.Workflows = workflows
		f.clock.SetTime(collection.collectionUntil)
		for range 3 {
			f.executor.process(t.Context(), f.name)
		}
		if strings.Count(output.String(), `"level":"ERROR"`) != 1 || !strings.Contains(output.String(), `"msg":"terminal evidence incomplete"`) || f.executor.config.Metrics.IncompleteEvidence.Load() != 1 {
			t.Fatal("give-up lost or repeated its actionable ERROR", output.String())
		}
	})
}

func TestObservationRefusalAndOtherCallersRemainErrors(t *testing.T) {
	t.Parallel()
	for _, err := range []error{
		context.Canceled,
		context.DeadlineExceeded,
		errors.New("evidence refused"),
		errors.New(`container not found ("main")`),
		&nativebinding.Refusal{},
		&nativeReadError{apierrors.NewForbidden(schema.GroupResource{Resource: "workflows"}, "fixture", errors.New("read refused"))},
		&nativeReadError{errors.New("API disconnected")},
		ErrAbsent{},
	} {
		t.Run(fmt.Sprintf("%T/%s", err, err), func(t *testing.T) {
			var output bytes.Buffer
			e := &Executor{config: Config{Logger: slog.New(slog.NewJSONHandler(&output, nil))}}
			e.logError(t.Context(), "id", err)
			assertLogLevels(t, &output, "ERROR")
		})
	}
}

func assertLogLevels(t *testing.T, output *bytes.Buffer, want ...string) {
	t.Helper()
	lines := strings.Split(strings.TrimSpace(output.String()), "\n")
	if len(lines) != len(want) {
		t.Fatalf("got %d entries, want %v: %s", len(lines), want, output.String())
	}
	for i, line := range lines {
		var entry map[string]any
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			t.Fatal(err)
		}
		message := reasonObserve
		if want[i] == "INFO" {
			message = "native observation recovered"
		}
		if entry["level"] != want[i] || entry["run_id"] != "id" || entry["msg"] != message {
			t.Fatalf("want %s with unchanged text and run_id: %s", want[i], line)
		}
		if want[i] == "INFO" {
			if _, ok := entry["cause"]; ok {
				t.Fatal("recovery gained a cause", line)
			}
		} else if entry["cause"] == nil || entry["cause"] == "" {
			t.Fatal("error lost its cause", line)
		}
	}
}
