package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/logcontract"
	"github.com/oberthci/oberth/internal/runlog"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"github.com/oberthci/oberth/internal/store"
)

func TestArchiveReceiptTransferAtBound(t *testing.T) {
	t.Parallel()
	f := newDeliveryFixture(t)
	f.o.c.logs.BindArchiveOwner(f.o.c.store)
	archiveTestOK(t, f.o.c.logs.Append(t.Context(), f.run.ID, nil))
	receipts := archiveBoundReceipts(t, f.run.ID)
	// Seed a complete bounded index; CompleteArchive performs the actual synced
	// publication and validates every identity before its SQL handoff.
	name := filepath.Join(f.logDir, f.run.ID+".index.json")
	body, err := os.ReadFile(name)
	archiveTestOK(t, err)
	var index map[string]json.RawMessage
	archiveTestOK(t, json.Unmarshal(body, &index))
	index["infrastructure"], err = json.Marshal(receipts)
	archiveTestOK(t, err)
	body, err = json.Marshal(index)
	archiveTestOK(t, err)
	archiveTestOK(t, os.WriteFile(name, body, 0600))
	r, err := f.o.c.store.Run(t.Context(), f.run.ID)
	archiveTestOK(t, err)
	archiveTestOK(t, f.o.c.store.Finish(t.Context(), stateport.Action{}, stateport.RunUpdate{ID: r.ID, Revision: r.Revision, Status: stepmodel.RunPassed}))
	archiveTestOK(t, f.o.c.logs.CompleteArchive(t.Context(), r.ID, "workflow-uid", false))
	p, err := f.o.c.logs.PrepareArchive(t.Context(), r.ID)
	archiveTestOK(t, err)
	if n := len(p.Snapshot.Infrastructure); n > logcontract.MaxInfrastructureBytes || n < logcontract.MaxInfrastructureBytes-logcontract.MaxInfrastructureRecords {
		t.Fatal("fixture missed serialization bound", n)
	}
	beforeDB := archiveAllocated(t, f.o.c.config.DatabaseFile)
	beforeWAL := archiveAllocated(t, f.o.c.config.DatabaseFile+"-wal")
	archiveTestOK(t, f.o.c.store.BeginArchivePurge(t.Context(), stateport.Action{Actor: "operator"}, store.ArchiveTransfer{RunID: r.ID, Receipt: "bound", Snapshot: p.Snapshot}))
	_, err = p.Resolve(t.Context())
	archiveTestOK(t, err)
	state, err := f.o.c.store.ArchiveState(t.Context(), r.ID)
	archiveTestOK(t, err)
	assertTransferredFields(t, *state.Snapshot, receipts)
	peakWAL := archiveAllocated(t, f.o.c.config.DatabaseFile+"-wal")
	archiveTestOK(t, f.o.c.store.Close()) // Last connection checkpoints committed WAL.
	checkpointDB := archiveAllocated(t, f.o.c.config.DatabaseFile)
	metadata, err := json.Marshal(p.Snapshot.Proof)
	archiveTestOK(t, err)
	t.Logf("P1 transfer: infrastructure=%d metadata=%d DB=%d->%d WAL=%d->%d conservative_overlap_growth=%d", len(p.Snapshot.Infrastructure), len(metadata), beforeDB, checkpointDB, beforeWAL, peakWAL, max(int64(0), checkpointDB-beforeDB)+max(int64(0), peakWAL-beforeWAL))
}

func archiveBoundReceipts(t *testing.T, id string) []runlog.InfrastructureReceipt {
	t.Helper()
	entries := make([]runlog.InfrastructureReceipt, logcontract.MaxInfrastructureRecords)
	for i := range entries {
		entries[i] = runlog.InfrastructureReceipt{RunID: id, WorkflowUID: "workflow-uid", NodeID: fmt.Sprint("node-", i), PodUID: fmt.Sprint("pod-", i), Kind: "source", Delivered: i%2 == 0}
	}
	body, err := json.Marshal(entries)
	archiveTestOK(t, err)
	padding := strings.Repeat("s", (logcontract.MaxInfrastructureBytes-len(body))/len(entries))
	for i := range entries {
		entries[i].Step = padding
	}
	return entries
}

func archiveAllocated(t *testing.T, name string) int64 {
	t.Helper()
	info, err := os.Stat(name)
	archiveTestOK(t, err)
	usage, ok := logcontract.FileStorage(info)
	if !ok {
		t.Fatal("physical allocation unavailable")
	}
	return usage.Allocated
}
