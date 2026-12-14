package argojob

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"testing/synctest"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/runlog"
	"github.com/oberthci/oberth/internal/stateport"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

type shutdownLogStore struct {
	LogStore
	fail  func(context.Context) error
	calls int
}

func (s *shutdownLogStore) Track(ctx context.Context, _ string, _ []runlog.ContainerLog) error {
	s.calls++
	return s.fail(ctx)
}
func (*shutdownLogStore) KeepFollowing(string, []runlog.ContainerLog) {}
func (s *shutdownLogStore) ReserveFinal(ctx context.Context, _ string, _ runlog.ContainerLog) (*runlog.Reservation, error) {
	s.calls++
	return nil, s.fail(ctx)
}

type shutdownLogCache struct {
	Cache
	pod *core.Pod
}

func (c shutdownLogCache) Pods(string) []*core.Pod { return []*core.Pod{c.pod} }

func TestShutdownCaptureAndObservationLogging(t *testing.T) {
	for _, operation := range []string{"capture", "observation"} {
		for _, failure := range []string{"canceled", "locked", "log canceled", "deadline", "API lost"} {
			for _, shutdown := range []bool{false, true} {
				name := operation + "/" + failure + map[bool]string{false: "/live", true: "/shutdown"}[shutdown]
				t.Run(name, func(t *testing.T) {
					synctest.Test(t, func(t *testing.T) {
						checkShutdownCaptureLogging(t, operation, failure, shutdown)
					})
				})
			}
		}
	}
}

type shutdownRecoveryRuns struct {
	collectionRunReader
	stop context.CancelFunc
}

func (r shutdownRecoveryRuns) Runs(context.Context, stateport.RunFilter) ([]stateport.Run, error) {
	r.stop()
	return nil, context.Canceled
}

func TestShutdownRecoveryLogging(t *testing.T) {
	e, tr, _, _ := reviewR2Executor(t, &reviewR2Reporter{})
	defer e.collector.queue.ShutDown()
	e.Untrack(tr.binding.Workflow.Name)
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	e.config.Runs = shutdownRecoveryRuns{stop: stop}
	var output bytes.Buffer
	e.config.Logger = slog.New(slog.NewTextHandler(&output, nil))
	if err := e.Run(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if output.Len() != 0 {
		t.Fatal("shutdown recovery logged a fault", output.String())
	}
}

func TestShutdownFinalDrainFailureRemainsError(t *testing.T) {
	e, _, memory, _ := timingFixture(t)
	memory.failure = fmt.Errorf("final receipt write failed: %w", context.Canceled)
	var output bytes.Buffer
	e.config.Logger = slog.New(slog.NewTextHandler(&output, nil))
	ctx, stop := context.WithCancel(t.Context())
	stop()
	if err := e.Run(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if len(memory.writes) != 1 || strings.Count(output.String(), "level=ERROR") != 1 || !strings.Contains(output.String(), memory.failure.Error()) {
		t.Fatal("final uncancelled drain failure was hidden", len(memory.writes), output.String())
	}
}

type shutdownInfrastructure struct {
	InfrastructureStore
	stop context.CancelFunc
}

func (s shutdownInfrastructure) Infrastructure(context.Context, string) ([]runlog.InfrastructureReceipt, error) {
	s.stop()
	return nil, context.Canceled
}

func TestShutdownDeliveryObservationLogging(t *testing.T) {
	for _, shutdown := range []bool{false, true} {
		t.Run(map[bool]string{false: "live", true: "shutdown"}[shutdown], func(t *testing.T) {
			e, tr, native, _ := reviewR2Executor(t, &reviewR2Reporter{})
			defer e.collector.queue.ShutDown()
			native.w.Status.Phase = wf.WorkflowRunning
			ctx, stop := context.WithCancel(t.Context())
			defer stop()
			trigger := func() {}
			if shutdown {
				trigger = stop
			}
			e.config.Infrastructure = shutdownInfrastructure{stop: trigger}
			var output bytes.Buffer
			e.config.Logger = slog.New(slog.NewTextHandler(&output, nil))
			e.process(ctx, tr.binding.Workflow.Name)
			want := 1
			if shutdown {
				want = 0
			}
			if strings.Count(output.String(), "level=ERROR") != want {
				t.Fatal("delivery observation lost shutdown scope", output.String())
			}
		})
	}
}

func checkShutdownCaptureLogging(t *testing.T, operation, failure string, shutdown bool) {
	t.Helper()

	e, tr, native, _ := reviewR2Executor(t, &reviewR2Reporter{})
	defer e.collector.queue.ShutDown()
	var output bytes.Buffer
	e.config.Logger = slog.New(slog.NewTextHandler(&output, nil))
	parent, stop := context.WithCancel(t.Context())
	defer stop()
	logs := &shutdownLogStore{fail: func(ctx context.Context) error {
		if shutdown {
			stop()
		}
		return shutdownLogFailure(ctx, failure)
	}}
	e.config.Logs = logs
	if operation == "capture" {
		e.captureBatch(parent, captureJob{binding: tr.binding, entries: []runlog.ContainerLog{{Step: "build", PodUID: "pod", Container: "main"}}})
	} else {
		native.w.Status.Phase = wf.WorkflowRunning
		p := &core.Pod{ObjectMeta: meta.ObjectMeta{Name: "pod", Namespace: "ci", UID: "pod", Labels: map[string]string{"workflows.argoproj.io/workflow": native.w.Name}, Annotations: map[string]string{"workflows.argoproj.io/node-id": "n", "workflows.argoproj.io/node-name": "run.build"}, OwnerReferences: []meta.OwnerReference{{APIVersion: "argoproj.io/v1alpha1", Kind: "Workflow", Name: native.w.Name, UID: native.w.UID, Controller: new(true)}}}, Spec: core.PodSpec{Containers: []core.Container{{Name: "main"}}}, Status: core.PodStatus{ContainerStatuses: []core.ContainerStatus{{Name: "main", State: core.ContainerState{Running: &core.ContainerStateRunning{}}}}}}
		e.config.Cache = shutdownLogCache{Cache: native, pod: p}
		e.process(parent, tr.binding.Workflow.Name)
	}
	if logs.calls < 1 || operation == "observation" && logs.calls != 1 {
		t.Fatal("failure boundary was not reached", logs.calls, output.String())
	}
	want := 1
	if shutdown {
		want = 0
	}
	if shutdown && failure == "API lost" {
		want = 1
	}
	if got := strings.Count(output.String(), "level=ERROR"); got != want {
		t.Fatalf("got %d errors, want %d: %s", got, want, output.String())
	}
	if tr.completed || tr.lost {
		t.Fatal("log failure changed execution state", tr.completed, tr.lost)
	}
}

func shutdownLogFailure(ctx context.Context, failure string) error {
	switch failure {
	case "canceled":
		return context.Canceled
	case "locked":
		return publicerr.New(publicerr.Unavailable, "database writer is locked", "Try again.", ctx.Err())
	case "log canceled":
		return publicerr.New(publicerr.Unavailable, "log operation canceled", "Try again.", ctx.Err())
	case "deadline":
		<-ctx.Done()
		return ctx.Err()
	default:
		return errors.New("API disconnected")
	}
}
