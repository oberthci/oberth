package main

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/logcontract"
	"github.com/oberthci/oberth/internal/runlog"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"github.com/oberthci/oberth/internal/store"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func archiveTestOK(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func archiveTransferFixture(t *testing.T) (deliveryFixture, []runlog.InfrastructureReceipt) {
	t.Helper()
	return archiveTransferFixtureFor(t, "run-delivery")
}

func archiveTransferFixtureFor(t *testing.T, id string) (deliveryFixture, []runlog.InfrastructureReceipt) {
	t.Helper()
	f := newDeliveryFixtureFor(t, id)
	f.o.c.logs.BindArchiveOwner(f.o.c.store)
	prepareArchiveNative(t, f)
	entry := runlog.ContainerLog{NodeID: "node", Step: f.run.Admission.Plan.Entries[0].Path, PodUID: string(f.pod.UID), PodName: f.pod.Name, Namespace: f.pod.Namespace, Container: "main", Main: true}
	reservation, err := f.o.c.logs.ReserveFinal(t.Context(), f.run.ID, entry)
	archiveTestOK(t, err)
	archiveTestOK(t, reservation.Capture(t.Context(), runlog.CaptureRequest{Source: io.NopCloser(strings.NewReader("retained output\n")), Complete: true}))
	var receipts []runlog.InfrastructureReceipt
	for i, kind := range []string{"source", "secret", "source", "secret", "source", "secret", "source"} {
		r := runlog.InfrastructureReceipt{RunID: f.run.ID, WorkflowUID: string(f.w.UID), NodeID: "node", Step: "build", PodUID: "pod-uid", PodRestarts: int32(i), Kind: kind, StartedAt: time.Unix(100, 123).UTC(), FinishedAt: time.Unix(101+int64(i), 456).UTC(), Delivered: i != 1 && i != 6}
		if i == 2 {
			r.PodUID, r.NodeID, r.StartedAt = "replacement", "replacement-node", time.Time{}
		}
		if i == 3 {
			r.FinishedAt = time.Time{}
		}
		if i == 4 {
			r.StartedAt = r.FinishedAt.Add(time.Second)
		}
		if i == 5 {
			r.StartedAt, r.FinishedAt = time.Time{}, time.Time{}
		}
		archiveTestOK(t, f.o.c.logs.RecordInfrastructure(t.Context(), r))
		receipts = append(receipts, r)
	}
	started, finished := time.Unix(100, 123).UTC(), time.Unix(110, 456).UTC()
	archiveTestOK(t, f.o.c.store.SaveProgress(t.Context(), f.run.ID, stateport.Progress{Steps: []stepmodel.RunStep{{Path: f.run.Admission.Plan.Entries[0].Path, Name: "build", Status: stepmodel.StepPassed, CredentialIntent: true, StartedAt: &started, FinishedAt: &finished}}}))
	r, err := f.o.c.store.Run(t.Context(), f.run.ID)
	archiveTestOK(t, err)
	archiveTestOK(t, f.o.c.store.Finish(t.Context(), stateport.Action{Actor: "operator"}, stateport.RunUpdate{ID: r.ID, Revision: r.Revision, Status: stepmodel.RunPassed}))
	archiveTestOK(t, f.o.c.logs.CompleteArchive(t.Context(), r.ID, string(f.w.UID), false))
	return f, receipts
}

func prepareArchiveNative(t *testing.T, f deliveryFixture) {
	t.Helper()
	f.w.Status.Phase = wf.WorkflowSucceeded
	for id, n := range f.w.Status.Nodes {
		n.Phase = wf.NodeSucceeded
		f.w.Status.Nodes[id] = n
	}
	_, err := f.o.cluster.Argo.ArgoprojV1alpha1().Workflows(f.w.Namespace).Update(t.Context(), f.w, meta.UpdateOptions{})
	archiveTestOK(t, err)
	f.pod.Spec.Containers = []core.Container{{Name: "main", Image: "fixture"}}
	f.pod.Status.Phase = core.PodSucceeded
	f.pod.Status.ContainerStatuses = []core.ContainerStatus{{Name: "main", State: core.ContainerState{Terminated: &core.ContainerStateTerminated{ExitCode: 0}}}}
	_, err = f.o.cluster.Kube.CoreV1().Pods(f.pod.Namespace).UpdateStatus(t.Context(), f.pod, meta.UpdateOptions{})
	archiveTestOK(t, err)
}

func TestPurgeReceiptTransfer(t *testing.T) {
	t.Parallel()
	f, receipts := archiveTransferFixture(t)
	p, err := f.o.c.logs.PrepareArchive(t.Context(), f.run.ID)
	archiveTestOK(t, err)
	assertTransferredFields(t, p.Snapshot, receipts)
	in := store.ArchiveTransfer{RunID: f.run.ID, Receipt: "retained-receipt", Snapshot: p.Snapshot}
	for range 2 {
		archiveTestOK(t, f.o.c.store.BeginArchivePurge(t.Context(), stateport.Action{Actor: "operator"}, in))
	}
	confirmed, err := p.Resolve(t.Context())
	archiveTestOK(t, err)
	if !confirmed {
		t.Fatal("complete transfer not confirmed")
	}
	// Model native GC and index removal. Destructive protocol fault recovery is
	// tested separately; ownership and read routing must already be independent.
	archiveTestOK(t, f.o.cluster.Argo.ArgoprojV1alpha1().Workflows(f.w.Namespace).Delete(t.Context(), f.w.Name, meta.DeleteOptions{}))
	archiveTestOK(t, f.o.cluster.Kube.CoreV1().Pods(f.pod.Namespace).Delete(t.Context(), f.pod.Name, meta.DeleteOptions{}))
	f.w, f.pod = nil, nil
	restartArchiveOwners(t, f)
	err = (serverLogs{owner: f.o}).Purge(t.Context(), f.run)
	archiveTestOK(t, err)
	assertTransferredRead(t, f.o.c.logs, f.run.ID)
	assertTransferRestore(t, f, p.Snapshot)
	for range 2 {
		archiveTestOK(t, f.o.c.store.FinishPurge(t.Context(), stateport.Action{Actor: "operator"}, f.run.ID, in.Receipt))
	}
	assertTransferRestore(t, f, p.Snapshot)
}

func assertTransferredFields(t *testing.T, snapshot logcontract.ArchiveSnapshot, want []runlog.InfrastructureReceipt) {
	t.Helper()
	var got []runlog.InfrastructureReceipt
	archiveTestOK(t, json.Unmarshal(snapshot.Infrastructure, &got))
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("transferred fields differ: %#v / %#v", got, want)
	}
	if snapshot.Proof.Generation == 0 || snapshot.Proof.Digest == "" || !snapshot.Proof.Body.Present || !snapshot.Proof.Index.Present {
		t.Fatal("missing ownership proof", snapshot.Proof)
	}
}

func assertTransferredRead(t *testing.T, logs *runlog.Store, id string) {
	t.Helper()
	got, err := logs.Infrastructure(t.Context(), id)
	archiveTestOK(t, err)
	if len(got) != 2 {
		t.Fatal("SQL routing lost history or revived success", got)
	}
	want := map[string]int32{"source": 6, "secret": 1}
	for _, r := range got {
		if r.PodRestarts != want[r.Kind] || r.Delivered {
			t.Fatal("transferred failure changed", r)
		}
		delete(want, r.Kind)
	}
	if len(want) != 0 {
		t.Fatal("missing source or secret failure", want)
	}
	if _, _, err := logs.Read(t.Context(), id, runlog.ReadRequest{}); err == nil {
		t.Fatal("pending transfer read a deleted index as empty")
	}
	if err := logs.Append(t.Context(), id, []byte("late")); err == nil {
		t.Fatal("durable receipt admitted a late writer")
	}
}

func assertTransferRestore(t *testing.T, f deliveryFixture, want logcontract.ArchiveSnapshot) {
	t.Helper()
	options := stateport.Options{Protocol: stateport.DefaultProtocol(), Schema: store.Schema, WithHistory: true}
	var image bytes.Buffer
	_, err := f.o.c.store.Snapshot(t.Context(), options, &image)
	archiveTestOK(t, err)
	backup, err := store.NewBackup(filepath.Join(t.TempDir(), "source.db"))
	archiveTestOK(t, err)
	destination := filepath.Join(t.TempDir(), "restored.db")
	_, err = backup.Restore(t.Context(), stateport.RestoreRequest{Options: options, Destination: destination}, bytes.NewReader(image.Bytes()))
	archiveTestOK(t, err)
	db, err := store.Open(t.Context(), destination, store.DefaultOptions(f.o.c.clock.Now))
	archiveTestOK(t, err)
	defer func() { _ = db.Close() }()
	state, err := db.ArchiveState(t.Context(), f.run.ID)
	archiveTestOK(t, err)
	if state.Snapshot == nil || !reflect.DeepEqual(*state.Snapshot, want) || state.BegunAt.IsZero() {
		t.Fatal("backup/restore lost immutable transfer", state)
	}
	original, err := f.o.c.store.ArchiveState(t.Context(), f.run.ID)
	archiveTestOK(t, err)
	if !reflect.DeepEqual(original, state) {
		t.Fatal("restore changed receipt identity, times or completion", original, state)
	}
	assertRetainedArchiveSQL(t, f, db)
	logs, err := runlog.Open(t.Context(), t.TempDir(), 4096)
	archiveTestOK(t, err)
	defer func() { _ = logs.Close() }()
	logs.BindArchiveOwner(db)
	assertTransferredRead(t, logs, f.run.ID)
}

func restartArchiveOwners(t *testing.T, f deliveryFixture) {
	t.Helper()
	archiveTestOK(t, f.o.c.logs.Close())
	archiveTestOK(t, f.o.c.store.Close())
	db, err := store.Open(t.Context(), f.o.c.config.DatabaseFile, store.DefaultOptions(f.o.c.clock.Now))
	archiveTestOK(t, err)
	t.Cleanup(func() { _ = db.Close() })
	logs, err := runlog.Open(t.Context(), f.logDir, 4096)
	archiveTestOK(t, err)
	logs.BindArchiveOwner(db)
	f.o.c.store, f.o.c.logs = db, logs
	assertTransferredRead(t, logs, f.run.ID)
}

func assertRetainedArchiveSQL(t *testing.T, f deliveryFixture, restored *store.Store) {
	t.Helper()
	want, err := f.o.c.store.Run(t.Context(), f.run.ID)
	archiveTestOK(t, err)
	got, err := restored.Run(t.Context(), f.run.ID)
	archiveTestOK(t, err)
	wantSteps, err := f.o.c.store.Steps(t.Context(), f.run.ID)
	archiveTestOK(t, err)
	gotSteps, err := restored.Steps(t.Context(), f.run.ID)
	archiveTestOK(t, err)
	if !reflect.DeepEqual(want, got) || !reflect.DeepEqual(wantSteps, gotSteps) || len(gotSteps) != 1 {
		t.Fatal("transfer/restore changed retained run, admission, credential or native step facts", got, gotSteps)
	}
}

func TestArchiveStartupInstallsReceiptAdmissionBeforeWriters(t *testing.T) {
	t.Parallel()
	f, _ := archiveTransferFixture(t)
	p, err := f.o.c.logs.PrepareArchive(t.Context(), f.run.ID)
	archiveTestOK(t, err)
	archiveTestOK(t, f.o.c.store.BeginArchivePurge(t.Context(), stateport.Action{Actor: "operator"}, store.ArchiveTransfer{RunID: f.run.ID, Receipt: "receipt", Snapshot: p.Snapshot}))
	_, err = p.Resolve(t.Context())
	archiveTestOK(t, err)
	archiveTestOK(t, f.o.c.logs.Close())
	archiveTestOK(t, f.o.c.store.Close())
	c := testComposition(t)
	c.config = f.o.c.config
	parts, err := openStorage(t.Context(), c)
	archiveTestOK(t, err)
	defer func() {
		for i := len(parts) - 1; i >= 0; i-- {
			if parts[i].Close != nil {
				_ = parts[i].Close(t.Context())
			}
		}
	}()
	assertTransferredRead(t, c.logs, f.run.ID)
}

func TestArchiveProductionPreparationTransfersBeforeRemoval(t *testing.T) {
	f, receipts := archiveTransferFixture(t)
	bodyName := filepath.Join(f.logDir, f.run.ID+".log")
	indexName := filepath.Join(f.logDir, f.run.ID+".index.json")
	body, err := os.ReadFile(bodyName)
	archiveTestOK(t, err)
	index, err := os.ReadFile(indexName)
	archiveTestOK(t, err)
	for range 2 {
		err = (serverLogs{owner: f.o}).PreparePurge(t.Context(), f.run, stateport.Action{Actor: "operator", Reason: "retention"})
		archiveTestOK(t, err)
	}
	state, err := f.o.c.store.ArchiveState(t.Context(), f.run.ID)
	archiveTestOK(t, err)
	if state.Snapshot == nil || state.Completed || state.Receipt != "logs:"+f.run.ID {
		t.Fatal("P1 did not retain complete pending intent", state)
	}
	assertTransferredFields(t, *state.Snapshot, receipts)
	afterBody, err := os.ReadFile(bodyName)
	archiveTestOK(t, err)
	afterIndex, err := os.ReadFile(indexName)
	archiveTestOK(t, err)
	if !bytes.Equal(body, afterBody) || !bytes.Equal(index, afterIndex) {
		t.Fatal("P1 removed or changed retained files")
	}
	assertArchiveTransferAudit(t, f)
}

func assertArchiveTransferAudit(t *testing.T, f deliveryFixture) {
	t.Helper()
	rows, _, err := f.o.c.store.Audit(t.Context(), 0, 100)
	archiveTestOK(t, err)
	count := 0
	for _, row := range rows {
		if row.Action != "logs.purge.begin" {
			continue
		}
		count++
		var details map[string]string
		archiveTestOK(t, json.Unmarshal([]byte(row.Details), &details))
		if row.Actor != "operator" || details["reason"] != "retention" || details["receipt"] != "logs:"+f.run.ID || len(details) != 2 {
			t.Fatal("transfer audit lost actor/reason or duplicated snapshot", row)
		}
	}
	if count != 1 {
		t.Fatal("repeated transfer duplicated audit", count)
	}
}

func TestArchiveReopenClearsDurableHandoff(t *testing.T) {
	f, _ := archiveTransferFixture(t)
	before, err := f.o.c.store.ArchiveState(t.Context(), f.run.ID)
	archiveTestOK(t, err)
	archiveTestOK(t, f.o.c.logs.Append(t.Context(), f.run.ID, []byte("new generation")))
	after, err := f.o.c.store.ArchiveState(t.Context(), f.run.ID)
	archiveTestOK(t, err)
	if after.Handoff != nil || after.Generation <= before.Generation {
		t.Fatal("new writer retained old SQL handoff", before, after)
	}
}
