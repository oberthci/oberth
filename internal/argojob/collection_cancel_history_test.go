package argojob_test

import (
	"context"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"testing"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/runlog"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"github.com/oberthci/oberth/internal/store"
	core "k8s.io/api/core/v1"
)

func TestCancelledTTLCollectionKeepsHistoryAfterNativeDeletion(t *testing.T) {
	t.Parallel()
	for _, queued := range []bool{false, true} {
		t.Run(map[bool]string{false: "during-step", true: "queued"}[queued], func(t *testing.T) {
			t.Parallel()
			checkCancelledCollectionHistory(t, queued)
		})
	}
}

func checkCancelledCollectionHistory(t *testing.T, queued bool) {
	t.Helper()
	db, f, b, pod := collectionFixture(t)
	f.Object.DeletionTimestamp = nil
	f.Object.Status.FinishedAt = meta.Now()
	f.Object.Spec.Shutdown = wf.ShutdownStrategyTerminate
	f.Object.Status.Phase = wf.WorkflowFailed
	n := f.Object.Status.Nodes["one"]
	n.Phase = wf.NodeFailed
	f.Object.Status.Nodes[n.ID] = n
	pod.Status.Phase = core.PodFailed
	if queued {
		pod = nil
	}
	row, err := db.Run(t.Context(), b.RunID)
	compositionOK(t, err)
	compositionOK(t, db.Finish(t.Context(), stateport.Action{}, stateport.RunUpdate{ID: row.ID, Revision: row.Revision, Status: stepmodel.RunCancelled}))
	logs, err := runlog.Open(t.Context(), t.TempDir(), 4096)
	compositionOK(t, err)
	logs.BindArchiveOwner(db)
	defer func() { compositionOK(t, logs.Close()) }()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	before := f.Object.DeepCopy()
	native := collectionNative{Workflows: f, collected: func(w *wf.Workflow) {
		defer cancel()
		if w.Spec.TTLStrategy == nil || w.Spec.TTLStrategy.SecondsAfterCompletion == nil || *w.Spec.TTLStrategy.SecondsAfterCompletion != 0 {
			t.Fatal("cancelled archive retained its old TTL", w.Spec.TTLStrategy)
		}
		assertCancelledArchive(t, db, b.RunID)
		if !queued {
			exerciseCancelledTTLUpdate(t, before, w, pod)
		}
		f.Object = nil // Model native deletion after the completed archive handoff.
		cancel()
	}}
	pods := &fake.Pods{Object: pod}
	cache := &fake.Cache{WorkflowObject: f.Object}
	if pod != nil {
		cache.PodObjects = []*core.Pod{pod}
	}
	e := argojob.New(argojob.Config{Runs: db, Progress: db, Logs: logs, Workflows: native, Pods: pods, Cache: cache, Now: compositionClock})
	cache.Changed(b.Workflow.Name)
	_ = e.Run(ctx)
	if f.Object != nil {
		t.Fatal("cancelled Workflow was not deleted", ctx.Err())
	}
	assertCancelledRecord(t, db, b.RunID, queued)
	body, _, err := logs.Read(t.Context(), b.RunID, runlog.ReadRequest{OwnOnly: true})
	compositionOK(t, err)
	if !queued && string(body) != "container output\n" {
		t.Fatal("native deletion lost archived logs", string(body))
	}
}

func assertCancelledRecord(t *testing.T, db *store.Store, id string, queued bool) {
	t.Helper()
	after, err := db.Run(t.Context(), id)
	compositionOK(t, err)
	nodes, err := db.Nodes(t.Context(), id)
	compositionOK(t, err)
	if after.Status != stepmodel.RunCancelled || (!queued && !after.EvidenceComplete) || len(nodes) != 1 {
		t.Fatal("native deletion lost terminal record", after, nodes)
	}
}

func assertCancelledArchive(t *testing.T, db *store.Store, id string) {
	t.Helper()
	archive, err := db.ArchiveState(t.Context(), id)
	compositionOK(t, err)
	if archive.Handoff == nil {
		t.Error("native deletion preceded archive handoff")
	}
}
