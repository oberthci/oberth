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
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"github.com/oberthci/oberth/internal/store"
	core "k8s.io/api/core/v1"
)

type collectionEvidenceRefusal struct {
	*store.Store
	stop context.CancelFunc
}

func (s collectionEvidenceRefusal) BeginEvidence(context.Context, stateport.Action, stateport.EvidenceStart) (int64, error) {
	s.stop()
	return 0, errors.New("evidence store unavailable")
}

func TestCollectionRecordsTerminalEvidenceBeforeReleaseAcrossRestart(t *testing.T) {
	t.Parallel()
	for _, status := range []stepmodel.RunStatus{stepmodel.RunPassed, stepmodel.RunFailed, stepmodel.RunCancelled} {
		t.Run(string(status), func(t *testing.T) {
			t.Parallel()
			db, f, b, pod := collectionFixture(t)
			want := stepmodel.StepPassed
			if status != stepmodel.RunPassed {
				f.Object.Status.Phase = wf.WorkflowFailed
				n := f.Object.Status.Nodes["one"]
				n.Phase = wf.NodeFailed
				f.Object.Status.Nodes[n.ID] = n
				pod.Status.ContainerStatuses[0].State.Terminated.ExitCode = 143
				want = stepmodel.StepFailed
			}
			if status == stepmodel.RunCancelled {
				f.Object.Spec.Shutdown = wf.ShutdownStrategyTerminate
			}
			r, err := db.Run(t.Context(), b.RunID)
			compositionOK(t, err)
			compositionOK(t, db.Finish(t.Context(), stateport.Action{}, stateport.RunUpdate{ID: r.ID, Revision: r.Revision, Status: status}))
			logs, err := runlog.Open(t.Context(), t.TempDir(), 4096)
			compositionOK(t, err)
			logs.BindArchiveOwner(db)
			defer func() { compositionOK(t, logs.Close()) }()
			cache := &fake.Cache{WorkflowObject: f.Object, PodObjects: []*core.Pod{pod}}
			config := argojob.Config{Runs: db, Progress: db, Logs: logs, Workflows: f, Pods: &fake.Pods{Object: pod}, Cache: cache, Now: compositionClock}
			// Crash after Finish, then interrupt recovery at the first evidence
			// write. The Workflow is already pending TTL deletion throughout.
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			config.Progress = collectionEvidenceRefusal{db, cancel}
			e := argojob.New(config)
			cache.Changed(b.Workflow.Name)
			_ = e.Run(ctx)
			cancel()
			// Only the first-attempt deadline metadata may be patched before evidence.
			if f.Patches != 1 || !slices.Contains(f.Object.Finalizers, nativebinding.RecordFinalizer) {
				t.Fatal("failed evidence write released the source")
			}
			ctx, cancel = context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			collected := false
			config.Progress = db
			config.Workflows = collectionNative{Workflows: f, collected: func(*wf.Workflow) {
				collected = true
				after, err := db.Run(t.Context(), b.RunID)
				compositionOK(t, err)
				nodes, err := db.Nodes(t.Context(), b.RunID)
				compositionOK(t, err)
				if after.Status != status || !after.EvidenceComplete || len(nodes) != 1 || nodes[0].Status != want {
					t.Error("TTL release preceded the complete terminal record", after, nodes)
				}
				cancel()
			}}
			e = argojob.New(config)
			cache.Changed(b.Workflow.Name)
			_ = e.Run(ctx)
			if !collected {
				t.Fatal("restart leaked the record finalizer", ctx.Err())
			}
		})
	}
}
