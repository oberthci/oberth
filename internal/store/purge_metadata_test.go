package store

import (
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/logcontract"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestPurgeMetadataOverflowLeavesFilesIntact(t *testing.T) {
	f := newPurgeComposition(t, false, false, false)
	files := f.files(t)
	p, err := f.logs.PrepareArchive(t.Context(), "run")
	requireOK(t, err)
	snapshot := p.Snapshot
	snapshot.Proof.WorkflowUID = strings.Repeat("w", 1300)
	if !validArchiveSnapshot(snapshot) {
		t.Fatal("fixture must fit the earlier transfer bound")
	}
	_, err = f.db.writer.ExecContext(t.Context(), `UPDATE runs SET archive_handoff=?,origin=json_set(origin,'$.workflow_uid',?) WHERE id='run'`, encode(snapshot.Proof), snapshot.Proof.WorkflowUID)
	requireOK(t, err)
	err = f.db.BeginArchivePurge(t.Context(), stateport.Action{Actor: "operator"}, ArchiveTransfer{"run", "receipt", snapshot})
	if err == nil {
		t.Fatal("metadata overflow authorized transfer")
	}
	_, lookup := p.Resolve(t.Context())
	requireOK(t, lookup)
	if f.files(t) != files {
		t.Fatal("metadata overflow changed owned files")
	}
}

func TestPurgeMetadataOverflowCannotGrowPendingRecord(t *testing.T) {
	f := newPurgeComposition(t, false, false, false)
	snapshot := f.transfer(t)
	snapshot.Proof.WorkflowUID = strings.Repeat("w", 1300)
	if !validArchiveSnapshot(snapshot) {
		t.Fatal("fixture must fit the earlier transfer bound")
	}
	_, err := f.db.writer.ExecContext(t.Context(), `UPDATE purge SET snapshot=? WHERE run_id='run'`, encode(snapshot))
	requireOK(t, err)
	err = f.db.RecordArchiveRemoval(t.Context(), "run", "receipt", logcontract.ArchiveRemoval{RemainingKnown: true, BodyRemaining: true, IndexRemaining: true})
	if err == nil {
		t.Fatal("pending metadata exceeded its reserved bound")
	}
	state, err := f.db.ArchiveState(t.Context(), "run")
	requireOK(t, err)
	if state.Removal != nil {
		t.Fatal("refused metadata update changed pending record")
	}
}
