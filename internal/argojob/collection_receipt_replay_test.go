package argojob_test

import (
	"context"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/runlog"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"github.com/oberthci/oberth/internal/testwait"
)

type replayArchives struct {
	*runlog.Store
	t *testing.T
}

func (s replayArchives) Containers(context.Context, string) ([]runlog.ContainerLog, error) {
	s.t.Error("committed handoff recaptured the index")
	return nil, context.Canceled
}

func TestArchiveFinalizerReplaysCommittedHandoffWithoutRecapture(t *testing.T) {
	db, f, b, _ := collectionFixture(t)
	r, err := db.Run(t.Context(), b.RunID)
	compositionOK(t, err)
	compositionOK(t, db.Finish(t.Context(), stateport.Action{}, stateport.RunUpdate{ID: r.ID, Revision: r.Revision, Status: stepmodel.RunPassed}))
	logs, err := runlog.Open(t.Context(), t.TempDir(), 4096)
	compositionOK(t, err)
	defer func() { _ = logs.Close() }()
	logs.BindArchiveOwner(db)
	compositionOK(t, logs.CompleteArchive(t.Context(), r.ID, b.Workflow.UID, true))
	ctx, cancel := testwait.Collection(t)
	defer cancel()
	collected := false
	native := collectionNative{Workflows: f, collected: func(*wf.Workflow) { collected = true; cancel() }}
	cache := &fake.Cache{WorkflowObject: f.Object}
	e := newTestExecutor(t, argojob.Config{Runs: db, Logs: replayArchives{logs, t}, Pods: &fake.Pods{}, Workflows: native, Cache: cache, Now: compositionClock})
	cache.Changed(b.Workflow.Name)
	_ = e.Run(ctx)
	if !collected {
		t.Fatal("failed native finalizer patch was not replayable", ctx.Err())
	}
}
