package main

import (
	"context"
	"io"
	"path/filepath"
	"strings"
	"testing"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"github.com/oberthci/oberth/internal/store"
)

func TestEndedPatchServiceReadsCheckpointWithoutNative(t *testing.T) {
	for _, status := range []stepmodel.RunStatus{stepmodel.RunPassed, stepmodel.RunFailed, stepmodel.RunCancelled} {
		t.Run(string(status), func(t *testing.T) { checkEndedPatchService(t, status) })
	}
}

func checkEndedPatchService(t *testing.T, status stepmodel.RunStatus) {
	t.Helper()
	f := newDeliveryFixture(t)
	config, w := preparePatchChannel(t, f, io.Discard)
	configurePatchChannels(t, &config, w, f.o.c.clock.Now)
	dir := filepath.Join(t.TempDir(), "checkpoints")
	config.PatchStore = assistpatch.NewCheckpoints(dir)
	id := sealEndedServicePatch(t, f, config, w)
	// Recreate both the executor and its checkpoint store; no Pod may supply bytes.
	config.PatchStore, config.Pods = assistpatch.NewCheckpoints(dir), nil
	native := config.Workflows.(*patchWorkflows)
	native.Object = nil
	svc := endedPatchService(t, f, newTestExecutor(t, config))
	if err := svc.Finished(t.Context(), service.FinishedRun{RunID: id, Status: status}); err != nil {
		t.Fatal("finish run", err)
	}
	r, err := f.o.c.store.Run(t.Context(), id)
	if err != nil || r.Assistance.Count != 1 || r.FinishedAt == nil || r.Assistance.Patch.State != "sealed" {
		t.Fatal("terminal producer lost sealed assistance", r.Assistance, err)
	}
	if err := svc.Shutdown(t.Context()); err != nil {
		t.Fatal(err)
	}
	svc = restartEndedPatchService(t, f, config, dir)
	call, err := svc.PrepareRunPatch(t.Context(), apicontract.Caller{Actor: actor.Actor{Identity: "operator", AuthMethod: "cert", Admin: true}}, apicontract.RunPatchArgs{ID: id})
	if err != nil {
		t.Fatal(err)
	}
	got, err := call(t.Context())
	if err != nil || !strings.Contains(got.Patch, "+"+patchChannelCanary+"\n") || !got.Available || native.Gets != 1 {
		t.Fatal("service could not read retained patch after native deletion", got, err, native.Gets)
	}
}

func sealEndedServicePatch(t *testing.T, f deliveryFixture, config argojob.Config, w *wf.Workflow) string {
	t.Helper()
	db := f.o.c.store
	id := w.Annotations[nativebinding.RunIDAnnotation]
	r, err := db.Run(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	q := stateport.HoldAction{RunID: id, Revision: r.Revision, Step: r.Admission.Plan.Entries[0].Path, NodeID: "node", PodUID: "held-pod-uid", Kind: "cycle", Cycle: &stateport.AssistCycleChange{Operation: "resume", NativeUID: r.Origin.NativeUID(), Generation: 1}}
	if err := db.Assist(t.Context(), stateport.Action{Actor: "operator"}, q); err != nil {
		t.Fatal("resume cycle", err)
	}
	s, err := assistpatch.Empty().Fold(1, assistpatch.Capture{Changes: map[string]assistpatch.Change{patchChannelPath: {File: assistpatch.File{Data: []byte(patchChannelCanary + "\n")}}}}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	rec := assistpatch.Recovery{Manifest: s.Manifest(id, r.Admission.SourceReceipt.Revision.Commit, r.Origin.NativeUID(), q.PodUID), Files: s.Overlay}
	if err := config.PatchStore.Save(t.Context(), assistpatch.EmptyChain(), rec); err != nil {
		t.Fatal(err)
	}
	r, err = db.Run(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	q.Revision = r.Revision
	metadata := s.Metadata
	metadata.Version = 0 // The durable cycle assigns the version.
	q.Cycle = &stateport.AssistCycleChange{Operation: "checkpoint", NativeUID: r.Origin.NativeUID(), Generation: 1, BeforeDigest: assistpatch.EmptyChain(), AfterDigest: s.Chain, Patch: &metadata}
	if err := db.Assist(t.Context(), stateport.Action{Actor: "operator"}, q); err != nil {
		t.Fatal("seal checkpoint metadata", err)
	}
	return id
}

func endedPatchService(t *testing.T, f deliveryFixture, native *argojob.Executor) *service.Service {
	t.Helper()
	o, db := f.o, f.o.c.store
	svc, err := service.New(t.Context(), service.Config{Publications: db, Promotions: db, MovingGit: o.cache,
		HoldStore: db, Holds: heldRuns{native}, Runs: db, Authority: patchChannelAuthority{}, Catalog: db, Events: db,
		Git: o, Source: serviceSource{o.wiring, "refs/heads/main"}, Exec: o, Starter: o.wiring, Logs: serverLogs{o},
		Now: o.c.clock.Now, NewID: func() string { return "patch-op" }, AfterFunc: func(d time.Duration, fn func()) service.Timer { return time.AfterFunc(d, fn) }, OnError: func(err error) { t.Error(err) }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := svc.Shutdown(context.Background()); err != nil {
			t.Error(err)
		}
	})
	return svc
}

func restartEndedPatchService(t *testing.T, f deliveryFixture, config argojob.Config, dir string) *service.Service {
	t.Helper()
	if err := f.o.c.store.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(t.Context(), f.o.c.config.DatabaseFile, store.DefaultOptions(f.o.c.clock.Now))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	f.o.c.store = db
	config.Runs, config.Progress = db, db
	config.PatchStore = assistpatch.NewCheckpoints(dir)
	return endedPatchService(t, f, newTestExecutor(t, config))
}
