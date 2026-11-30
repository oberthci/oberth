package store

import (
	"github.com/oberthci/oberth/internal/logcontract"
	"testing"
)

func TestPurgeNoWorkPreservesRemainingFacts(t *testing.T) {
	f := newPurgeStateFixture(t, false)
	f.transfer(t)
	progress := logcontract.ArchiveRemoval{RemainingKnown: true, BodyRemaining: true, IndexRemaining: true, Reason: "log purge stopped"}
	requireOK(t, f.db.RecordArchiveRemoval(t.Context(), "run", "receipt", progress))
	var before, after string
	requireOK(t, f.db.readers.QueryRowContext(t.Context(), `SELECT snapshot FROM purge WHERE run_id='run'`).Scan(&before))
	requireOK(t, f.db.RecordArchiveRemoval(t.Context(), "run", "receipt", logcontract.ArchiveRemoval{}))
	requireOK(t, f.db.readers.QueryRowContext(t.Context(), `SELECT snapshot FROM purge WHERE run_id='run'`).Scan(&after))
	if before != after {
		t.Fatal("no-work refusal erased remaining-file facts")
	}
}
