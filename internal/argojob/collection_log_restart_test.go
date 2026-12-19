package argojob_test

import (
	"context"
	"io"
	"strings"
	"sync/atomic"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/runlog"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"github.com/oberthci/oberth/internal/testwait"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

type restartingCollectionPods struct {
	*fake.Pods
	restarts, opens atomic.Int32
}

func (p *restartingCollectionPods) Get(ctx context.Context, name string, options meta.GetOptions) (*core.Pod, error) {
	pod, err := p.Pods.Get(ctx, name, options)
	if err != nil {
		return nil, err
	}
	for i := range pod.Status.ContainerStatuses {
		if pod.Status.ContainerStatuses[i].Name == "main" {
			pod.Status.ContainerStatuses[i].RestartCount = p.restarts.Load()
		}
	}
	return pod, nil
}

func (p *restartingCollectionPods) Logs(_ context.Context, _ string, options core.PodLogOptions) (io.ReadCloser, error) {
	if options.Container != "main" {
		return io.NopCloser(strings.NewReader(options.Container + " output\n")), nil
	}
	p.opens.Add(1)
	body := "later container output\n"
	if p.restarts.CompareAndSwap(0, 1) {
		body = "finished container output\n"
	}
	return io.NopCloser(strings.NewReader(body)), nil
}

func TestCollectionKeepsFinishedLogWhenRestartChangesDuringOpen(t *testing.T) {
	db, workflows, binding, pod := collectionFixture(t)
	logs, err := runlog.Open(t.Context(), t.TempDir(), 4096)
	compositionOK(t, err)
	logs.BindArchiveOwner(db)
	defer func() { compositionOK(t, logs.Close()) }()
	run, err := db.Run(t.Context(), binding.RunID)
	compositionOK(t, err)
	compositionOK(t, db.Finish(t.Context(), stateport.Action{}, stateport.RunUpdate{ID: run.ID, Revision: run.Revision, Status: stepmodel.RunPassed}))
	ctx, cancel := testwait.Collection(t)
	defer cancel()
	collected := false
	native := collectionNative{Workflows: workflows, collected: func(*wf.Workflow) { collected = true; cancel() }}
	pods := &restartingCollectionPods{Pods: &fake.Pods{Object: pod}}
	cache := &fake.Cache{WorkflowObject: workflows.Object, PodObjects: []*core.Pod{pod}}
	executor := newTestExecutor(t, argojob.Config{Runs: db, Progress: db, Logs: logs, Workflows: native, Pods: pods, Cache: cache, Now: compositionClock})
	cache.Changed(binding.Workflow.Name)
	_ = executor.Run(ctx)
	body, _, err := logs.Read(t.Context(), binding.RunID, runlog.ReadRequest{Selector: runlog.Selector{NodeID: "one", Container: "main"}})
	if err != nil || !collected || string(body) != "finished container output\n" || pods.opens.Load() != 1 {
		t.Fatal("finished log was discarded and replaced by a later container", string(body), pods.opens.Load(), collected, err)
	}
}
