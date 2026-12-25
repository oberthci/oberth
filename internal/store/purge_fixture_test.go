package store

import (
	"github.com/oberthci/oberth/internal/logcontract"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	purgefixture "github.com/oberthci/oberth/internal/store/storetest"
	"strings"
	"testing"
)

// C7's transaction tests consume the archive owner's contract values. Real-file
// handoff, removal and store composition are exercised by cmd/oberth.
type purgeStateFixture struct {
	db       *Store
	run      stateport.Run
	input    stateport.Acceptance
	snapshot logcontract.ArchiveSnapshot
}

func newPurgeStateFixture(t *testing.T, failed bool) purgeStateFixture {
	t.Helper()
	s := testStore(t)
	r, input := accepted(t, s, "run")
	requireOK(t, s.BindWorkflow(t.Context(), stateport.Action{Actor: "operator"}, runBinding(r)))
	generation, err := s.ReopenArchive(t.Context(), r.ID)
	requireOK(t, err)
	r, err = s.Run(t.Context(), r.ID)
	requireOK(t, err)
	status := stepmodel.RunPassed
	if failed {
		status = stepmodel.RunFailed
	}
	requireOK(t, s.Finish(t.Context(), stateport.Action{Actor: "operator"}, stateport.RunUpdate{ID: r.ID, Revision: r.Revision, Status: status}))
	r, err = s.Run(t.Context(), r.ID)
	requireOK(t, err)
	proof := logcontract.ArchiveProof{Version: logcontract.ArchiveVersion, Generation: generation, WorkflowUID: "uid", Digest: strings.Repeat("a", 64), Body: logcontract.ArchiveFile{Present: true, Device: 1, Inode: 2, Logical: 14, Allocated: 4096}, Index: logcontract.ArchiveFile{Present: true, Device: 1, Inode: 3, Logical: 2, Allocated: 4096}}
	requireOK(t, s.CommitArchive(t.Context(), r.ID, proof))
	return purgeStateFixture{s, r, input, logcontract.ArchiveSnapshot{Proof: proof, Infrastructure: []byte(`[{"Delivered":true},{"Delivered":false}]`)}}
}
func (f purgeStateFixture) transfer(t *testing.T) logcontract.ArchiveSnapshot {
	t.Helper()
	requireOK(t, f.db.BeginArchivePurge(t.Context(), stateport.Action{Actor: "operator", Reason: "retention"}, ArchiveTransfer{"run", "receipt", f.snapshot}))
	return f.snapshot
}
func (f purgeStateFixture) finish(t *testing.T) {
	t.Helper()
	requireOK(t, f.db.RecordArchiveRemoval(t.Context(), "run", "receipt", logcontract.ArchiveRemoval{RemainingKnown: true, DirectorySynced: true}))
	requireOK(t, f.db.FinishPurge(t.Context(), stateport.Action{Actor: "operator"}, "run", "receipt"))
}
func purgeRetainedRecords(t *testing.T, s *Store) map[string]string {
	t.Helper()
	return purgefixture.RetainedArchiveRecords(t, s.readers)
}

func TestPurgeReceiptTimeAbsentForPendingAndLegacy(t *testing.T) {
	t.Parallel()
	f := newPurgeStateFixture(t, false)
	f.transfer(t)
	for _, completed := range []bool{false, true} {
		if completed {
			f.finish(t)
			execute(t, f.db.writer, "UPDATE purge SET completed_at='' WHERE run_id='run'")
		}
		receipt, err := f.db.PurgeReceipt(t.Context(), "run")
		requireOK(t, err)
		if receipt.Completed != completed || !receipt.CompletedAt.IsZero() {
			t.Fatal("unexpected receipt", receipt)
		}
	}
}
