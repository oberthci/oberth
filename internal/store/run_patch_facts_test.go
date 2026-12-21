package store

import (
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/model"
)

func TestSchema34BackfillsPatchAttribution(t *testing.T) {
	path, _ := migrationFixturePath(t, 33)
	s, err := Open(t.Context(), path, testOptions())
	requireOK(t, err)
	t.Cleanup(func() { requireOK(t, s.Close()) })
	var mismatches int
	requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT count(*) FROM runs WHERE patch_actors!=`+patchActors).Scan(&mismatches))
	if mismatches != 0 {
		t.Fatal("migration did not preserve existing patch attribution", mismatches)
	}
	requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT count(*) FROM repositories WHERE run_count!=(SELECT count(*) FROM runs WHERE repo_id=repositories.id)`).Scan(&mismatches))
	if mismatches != 0 {
		t.Fatal("migration did not fill repository totals", mismatches)
	}
}

func TestRunPatchFactsFollowAuditAndRollback(t *testing.T) {
	s, r := assistFixture(t)
	q := cycleIntent(r, "build", 1)
	cycleWriteForTest(t, s, "opener", q)
	q.Argv, q.TimeoutS, q.Cycle.Operation = nil, 0, "checkpoint"
	q.Cycle.BeforeDigest, q.Cycle.AfterDigest = strings.Repeat("a", 64), strings.Repeat("b", 64)
	q.Cycle.Patch = &model.AssistPatch{State: "sealed", Digest: strings.Repeat("c", 64), Files: []string{"fixture.txt"}}
	cycleWriteForTest(t, s, "patcher", q)
	cycleWriteForTest(t, s, "observer", cycleResult(q, "passed"))
	var actors, expected string
	requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT patch_actors,`+patchActors+` FROM runs WHERE id=?`, r.ID).Scan(&actors, &expected))
	if actors != `["patcher"]` || actors != expected {
		t.Fatal("stored attribution diverged from assist/audit facts", actors, expected)
	}
	tx, err := s.writer.BeginTx(t.Context(), nil)
	requireOK(t, err)
	_, err = tx.ExecContext(t.Context(), `DELETE FROM assist_cycles WHERE run_id=?`, r.ID)
	requireOK(t, err)
	var changed string
	requireOK(t, tx.QueryRowContext(t.Context(), `SELECT patch_actors FROM runs WHERE id=?`, r.ID).Scan(&changed))
	if changed != "[]" {
		t.Fatal("derived fact did not change in the cycle transaction", changed)
	}
	requireOK(t, tx.Rollback())
	requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT patch_actors FROM runs WHERE id=?`, r.ID).Scan(&changed))
	if changed != actors {
		t.Fatal("rollback lost stored attribution", changed)
	}
}

func TestRunListRepositoryTotalSharesRunTransaction(t *testing.T) {
	s := testStore(t)
	seedUncachedRunList(t, s, 861)
	assert := func() {
		var mismatches int
		requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT count(*) FROM repositories WHERE run_count!=(SELECT count(*) FROM runs WHERE repo_id=repositories.id)`).Scan(&mismatches))
		if mismatches != 0 {
			t.Fatal("repository totals diverged from history", mismatches)
		}
	}
	assert()
	tx, err := s.writer.BeginTx(t.Context(), nil)
	requireOK(t, err)
	var before, after int
	requireOK(t, tx.QueryRowContext(t.Context(), `SELECT run_count FROM repositories WHERE id=1`).Scan(&before))
	_, err = tx.ExecContext(t.Context(), `UPDATE runs SET repo_id=2 WHERE sequence=1; DELETE FROM runs WHERE sequence=2`)
	requireOK(t, err)
	requireOK(t, tx.QueryRowContext(t.Context(), `SELECT run_count FROM repositories WHERE id=1`).Scan(&after))
	if after != before-1 {
		t.Fatal("repository move lost count in transaction", before, after)
	}
	requireOK(t, tx.Rollback())
	assert()
}
