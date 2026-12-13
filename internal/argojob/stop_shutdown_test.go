package argojob

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"testing/synctest"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/oberthci/oberth/internal/stateport"
)

type shutdownStopCache struct {
	Cache
	w    *wf.Workflow
	pods func()
}

func (c *shutdownStopCache) Workflow(string) (*wf.Workflow, bool) { return c.w, true }
func (c *shutdownStopCache) Pods(string) []*core.Pod              { c.pods(); return nil }

type shutdownStopRuns struct {
	collectionRunReader
	reads int
	read  func(context.Context) error
}

func (r *shutdownStopRuns) Runs(context.Context, stateport.RunFilter) ([]stateport.Run, error) {
	return nil, nil
}

func (r *shutdownStopRuns) Obligations(ctx context.Context, _ string) ([]stateport.Obligation, error) {
	r.reads++
	return nil, r.read(ctx)
}

func TestShutdownIsNotAFailedStop(t *testing.T) {
	refused := apierrors.NewForbidden(schema.GroupResource{Resource: "workflows"}, "run", errors.New("cannot create resource"))
	for name, point := range map[string]struct {
		observing bool
		result    error
	}{
		"while observing":         {observing: true},
		"while reading the stop":  {result: context.Canceled},
		"before a refusal":        {result: refused},
		"before a finished check": {},
	} {
		for _, collection := range []bool{false, true} {
			t.Run(name+map[bool]string{false: ", live", true: ", collection"}[collection], func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) { checkShutdownStop(t, collection, point.observing, point.result) })
			})
		}
	}
}

func checkShutdownStop(t *testing.T, collection, observing bool, result error) {
	t.Helper()
	e, live, native, _ := reviewR2Executor(t, &reviewR2Reporter{})
	defer e.collector.queue.ShutDown()
	native.w.Status.Phase = wf.WorkflowRunning
	worker, work := e, func(ctx context.Context) { _ = e.Run(ctx) }
	if collection {
		worker, work = e.collector, e.collector.runCollection
		worker.track(live.binding, live.plan, trackingSeed{})
	}
	var log bytes.Buffer
	cache := &shutdownStopCache{w: native.w, pods: func() {}}
	runs := &shutdownStopRuns{read: func(ctx context.Context) error { <-ctx.Done(); return ctx.Err() }}
	worker.config.Cache, worker.config.Runs, worker.config.Logger = cache, runs, slog.New(slog.NewTextHandler(&log, nil))
	name, key := live.binding.Workflow.Name, stopQueuePrefix+live.binding.Workflow.Name

	worker.process(t.Context(), name)
	if runs.reads != 1 || worker.queue.NumRequeues(key) != 1 || strings.Count(log.String(), "\n") != 1 {
		t.Fatal("a stop that timed out on a live server was not kept for retry", runs.reads, worker.queue.NumRequeues(key), log.String())
	}

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	stop := func() { cancel(); worker.queue.ShutDown() }
	reads := 2
	runs.read = func(context.Context) error { stop(); return result }
	if observing {
		cache.pods, reads = stop, 1
	}
	worker.queue.Add(name)
	work(ctx)
	_, refused := worker.stopRefusals.Load(name)
	if runs.reads != reads || worker.queue.NumRequeues(key) != 1 || refused || strings.Count(log.String(), "\n") != 1 {
		t.Fatal("shutdown was handled as a failed stop", runs.reads, worker.queue.NumRequeues(key), refused, log.String())
	}
}
