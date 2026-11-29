package store

import (
	"encoding/json"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/logcontract"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestPurgeMetadataWorstCaseFitsTwoKiB(t *testing.T) {
	f := newPurgeComposition(t, false, false, false)
	snapshot := f.transfer(t)
	p := &snapshot.Proof
	p.Generation = math.MaxInt64
	p.Body = logcontract.ArchiveFile{Present: true, Device: math.MaxUint64, Inode: math.MaxUint64, Logical: math.MaxInt64 / 2, Allocated: math.MaxInt64}
	p.Index = p.Body
	p.Index.Logical = math.MaxInt64 - p.Body.Logical
	// Fill the entire admitted proof/identity allowance, including JSON's
	// string escaping, rather than using the ordinary fixture's small proof.
	p.WorkflowUID = "w"
	for len(p.WorkflowUID) <= logcontract.MaxArchiveMetadataBytes && p.PurgeMetadataFits("run", "receipt") {
		p.WorkflowUID += "w"
	}
	if p.PurgeMetadataFits("run", "receipt") {
		t.Fatal("metadata admission has no finite bound")
	}
	p.WorkflowUID = strings.TrimSuffix(p.WorkflowUID, "w")
	if !p.PurgeMetadataFits("run", "receipt") || !validArchiveSnapshot(snapshot) {
		t.Fatal("largest admitted proof must be valid")
	}
	_, err := f.db.writer.ExecContext(t.Context(), `UPDATE purge SET snapshot=? WHERE run_id='run'`, encode(snapshot))
	requireOK(t, err)
	progress := logcontract.ArchiveRemoval{RemovedLogical: math.MaxInt64, Reason: strings.Repeat("<", 40)}
	requireOK(t, f.db.RecordArchiveRemoval(t.Context(), "run", "receipt", progress))
	state, err := f.db.ArchiveState(t.Context(), "run")
	requireOK(t, err)
	if state.Removal == nil || *state.Removal != progress {
		t.Fatal("worst-case removal facts did not round trip")
	}
	// Include every non-infrastructure protocol field and two maximum-width
	// RFC3339Nano timestamps, even though production writes shorter UTC times.
	stamp := time.Date(9999, 12, 31, 23, 59, 59, 999999999, time.FixedZone("max", 23*3600+59*60)).Format(time.RFC3339Nano)
	metadata := struct {
		Proof                logcontract.ArchiveProof
		RunID, Receipt       string
		Removal              *logcontract.ArchiveRemoval
		BegunAt, CompletedAt string
		Version              int
		Completed            bool
	}{*p, "run", "receipt", state.Removal, stamp, stamp, logcontract.ArchiveVersion, false}
	data, err := json.Marshal(metadata)
	requireOK(t, err)
	if !strings.Contains(string(data), strings.Repeat(`\u003c`, 40)) {
		t.Fatal("worst-case reason was not JSON escaped")
	}
	t.Logf("largest admitted proof plus identities and worst-case removal/protocol metadata: %d bytes", len(data))
	if len(data) > logcontract.MaxArchiveMetadataBytes {
		t.Fatal("worst-case purge metadata exceeded 2 KiB", len(data))
	}
}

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
