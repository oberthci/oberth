package argojob_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/runlog"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

type stopBeforeArchiveRelease struct {
	argojob.Workflows
	stop context.CancelFunc
}

func (w stopBeforeArchiveRelease) Patch(context.Context, argojob.PatchRequest) (*wf.Workflow, error) {
	w.stop()
	return nil, errors.New("crash after durable archive handoff, before finalizer release")
}

func TestCommittedHandoffSurvivesExpiredRestart(t *testing.T) {
	db, native, binding, pod := collectionFixture(t)
	native.Object.Status.FinishedAt = meta.NewTime(compositionClock())
	logs, err := runlog.Open(t.Context(), t.TempDir(), 4096)
	compositionOK(t, err)
	logs.BindArchiveOwner(db)
	defer func() { _ = logs.Close() }()
	cache := &fake.Cache{WorkflowObject: native.Object, PodObjects: []*core.Pod{pod}}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	reports := 1
	config := argojob.Config{Runs: db, Progress: db, Logs: logs, Workflows: stopBeforeArchiveRelease{native, cancel}, Pods: &fake.Pods{Object: pod}, Cache: cache, Now: compositionClock, Reporter: collectionReporter(t, db, native, &reports)}
	_ = newTestExecutor(t, config).Run(ctx)
	cancel()
	assertCollectedHistory(t, db, logs, binding.RunID)
	if !slices.Contains(native.Object.Finalizers, nativebinding.RecordFinalizer) {
		t.Fatal("bad crash fixture: finalizer already released")
	}

	ctx, cancel = context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	released := false
	config.Now = func() time.Time { return compositionClock().Add(25 * time.Hour) }
	config.Workflows = collectionNative{Workflows: native, collected: func(*wf.Workflow) { released = true; cancel() }}
	executor := newTestExecutor(t, config)
	cache.Changed(binding.Workflow.Name)
	_ = executor.Run(ctx)
	if !released {
		t.Fatal("restart failed to release", ctx.Err())
	}
	ready, err := logs.ArchiveReady(t.Context(), binding.RunID, binding.Workflow.UID)
	compositionOK(t, err)
	after, err := db.Run(t.Context(), binding.RunID)
	compositionOK(t, err)
	if !ready || !after.EvidenceComplete || native.Object.Annotations["oberth.ci/evidence-incomplete"] != "" {
		t.Fatalf("expired restart rewrote committed handoff: ready=%v evidence_complete=%v incomplete_marker=%q", ready, after.EvidenceComplete, native.Object.Annotations["oberth.ci/evidence-incomplete"])
	}
}
