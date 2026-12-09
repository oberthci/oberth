package main

import (
	"encoding/json"
	"fmt"
	"github.com/oberthci/oberth/internal/store"
	"os"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/logcontract"
	"github.com/oberthci/oberth/internal/runlog"
	"github.com/oberthci/oberth/internal/stateport"
)

func purgeStateBytes(t *testing.T, s *purgeDatabase) logcontract.StorageBytes {
	t.Helper()
	var total logcontract.StorageBytes
	for _, suffix := range []string{"", "-wal", "-shm"} {
		info, err := os.Stat(s.path + suffix)
		if os.IsNotExist(err) {
			continue
		}
		archiveTestOK(t, err)
		size, known := logcontract.FileStorage(info)
		if !known {
			t.Fatal("state allocation unavailable")
		}
		total.Logical += size.Logical
		total.Allocated += size.Allocated
	}
	return total
}

func TestPurgeTransferBudget(t *testing.T) {
	t.Parallel()
	f := newPurgeComposition(t, false, false, false)
	// Construct the largest accepted serialized infrastructure set through a
	// valid durable index, then let normal handoff and transfer consume it.
	archiveTestOK(t, f.logs.Append(t.Context(), "run", nil))
	name := f.directory + "/run.index.json"
	data, err := os.ReadFile(name)
	archiveTestOK(t, err)
	var index map[string]json.RawMessage
	archiveTestOK(t, json.Unmarshal(data, &index))
	entries := make([]runlog.InfrastructureReceipt, logcontract.MaxInfrastructureRecords)
	for i := range entries {
		entries[i] = runlog.InfrastructureReceipt{RunID: "run", WorkflowUID: "uid", NodeID: fmt.Sprintf("node-%d", i), Step: "build", PodUID: "pod", Kind: "source", Delivered: i%2 == 0}
	}
	body, err := json.Marshal(entries)
	archiveTestOK(t, err)
	remaining := logcontract.MaxInfrastructureBytes - len(body)
	for i := range entries {
		extra := min(remaining, 4096-len(entries[i].Step))
		entries[i].Step += strings.Repeat("s", extra)
		remaining -= extra
		if remaining == 0 {
			break
		}
	}
	body, err = json.Marshal(entries)
	archiveTestOK(t, err)
	if len(body) != logcontract.MaxInfrastructureBytes {
		t.Fatal("budget fixture missed exact transfer bound", len(body))
	}
	index["infrastructure"] = body
	data, err = json.Marshal(index)
	archiveTestOK(t, err)
	archiveTestOK(t, os.WriteFile(name, data, 0600))
	archiveTestOK(t, f.logs.CompleteArchive(t.Context(), "run", "uid", false))
	before := purgeStateBytes(t, f.db)
	snapshot := f.transfer(t)
	transferred := purgeStateBytes(t, f.db)
	f.finish(t)
	after := purgeStateBytes(t, f.db)
	peak := max(transferred.Logical-before.Logical, after.Logical-before.Logical, transferred.Allocated-before.Allocated, after.Allocated-before.Allocated)
	t.Logf("payload=%d infrastructure=%d pre_state=%+v transfer_state=%+v finished_state=%+v delta=%d reserve=%d", len(purgeJSON(snapshot)), len(snapshot.Infrastructure), before, transferred, after, peak, logcontract.ArchiveTransferReserve)
	if peak >= logcontract.ArchiveTransferReserve {
		t.Fatal("measured transfer exceeded 8 MiB headroom", peak)
	}
	state, err := f.db.ArchiveState(t.Context(), "run")
	archiveTestOK(t, err)
	if !state.Completed {
		t.Fatal("maximum transfer did not complete")
	}
	archiveTestOK(t, f.db.BeginArchivePurge(t.Context(), stateport.Action{Actor: "operator"}, store.ArchiveTransfer{RunID: "run", Receipt: "receipt", Snapshot: snapshot}))
}
