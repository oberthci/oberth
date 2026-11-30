package main

import (
	"github.com/oberthci/oberth/internal/logcontract"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/store"
	"strings"
	"testing"
)

func TestPurgeMetadataOverflowLeavesFilesIntact(t *testing.T) {
	f := newPurgeComposition(t, false, false, false)
	files := f.files(t)
	p, err := f.logs.PrepareArchive(t.Context(), "run")
	archiveTestOK(t, err)
	snapshot := p.Snapshot
	snapshot.Proof.WorkflowUID = strings.Repeat("w", 1300)
	if len(purgeJSON(snapshot.Proof)) > logcontract.MaxArchiveMetadataBytes {
		t.Fatal("fixture must fit the earlier transfer bound")
	}
	_, err = f.db.sql.ExecContext(t.Context(), `UPDATE runs SET archive_handoff=?,origin=json_set(origin,'$.workflow_uid',?) WHERE id='run'`, purgeJSON(snapshot.Proof), snapshot.Proof.WorkflowUID)
	archiveTestOK(t, err)
	err = f.db.BeginArchivePurge(t.Context(), stateport.Action{Actor: "operator"}, store.ArchiveTransfer{RunID: "run", Receipt: "receipt", Snapshot: snapshot})
	if err == nil {
		t.Fatal("metadata overflow authorized transfer")
	}
	_, lookup := p.Resolve(t.Context())
	archiveTestOK(t, lookup)
	if f.files(t) != files {
		t.Fatal("metadata overflow changed owned files")
	}
}
