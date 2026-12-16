package store

import "testing"

func assertObservationAccounting(t *testing.T, s *Store) {
	t.Helper()
	var mismatches int
	requireOK(t, s.readers.QueryRowContext(t.Context(), `WITH actual AS (
 SELECT owner,count(*) AS total FROM observations GROUP BY owner
 ) SELECT count(*) FROM observation_owners FULL OUTER JOIN actual USING(owner)
 WHERE retained IS NOT total`).Scan(&mismatches))
	if mismatches != 0 {
		t.Fatal("observation owner counts differ from stored Tasks", mismatches)
	}
}

func TestObservationAccountingMigratesAndTracksLifecycle(t *testing.T) {
	path, fixture := migrationFixturePath(t, 24)
	s, err := Open(t.Context(), path, testOptions())
	requireOK(t, err)
	t.Cleanup(func() { requireOK(t, s.Close()) })
	assertMigrationRecords(t, s, fixture)
	assertObservationAccounting(t, s)
	var owners, retained int
	requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT count(*),sum(retained) FROM observation_owners`).Scan(&owners, &retained))
	if owners != 2 || retained != 3 {
		t.Fatal("migration did not backfill retained owners", owners, retained)
	}
	row := budgetObservation(s, "owner", 0)
	row.Tool, row.Session = "events_wait", "watch-session"
	requireOK(t, s.InsertObservation(t.Context(), row))
	assertObservationAccounting(t, s)
	if err := s.InsertObservation(t.Context(), row); err == nil {
		t.Fatal("duplicate Task accepted")
	}
	assertObservationAccounting(t, s)
	row.Status, row.Revision = "completed", 2
	saved, err := s.SaveObservation(t.Context(), row, 1)
	requireOK(t, err)
	if !saved {
		t.Fatal("Task did not settle")
	}
	assertObservationAccounting(t, s)
	// SQL maintenance and rollback must preserve the same derived counts.
	tx, err := s.writer.BeginTx(t.Context(), nil)
	requireOK(t, err)
	_, err = tx.ExecContext(t.Context(), `DELETE FROM observations`)
	requireOK(t, err)
	requireOK(t, tx.Rollback())
	assertObservationAccounting(t, s)
	_, err = s.writer.ExecContext(t.Context(), `UPDATE observations SET owner='moved' WHERE owner='owner'`)
	requireOK(t, err)
	assertObservationAccounting(t, s)
	_, err = s.writer.ExecContext(t.Context(), `UPDATE observations SET expires=?`, s.options.Clock().UTC().Format(timestampFormat))
	requireOK(t, err)
	requireOK(t, s.InsertObservation(t.Context(), budgetObservation(s, "new", 0)))
	assertObservationAccounting(t, s)
	requireOK(t, s.Close())
	s, err = Open(t.Context(), path, testOptions())
	requireOK(t, err)
	assertObservationAccounting(t, s)
}

func TestObservationAccountingDiscountsExpiredBacklog(t *testing.T) {
	s := sizedObservationStore(t, 4)
	s.options.RetainedObservationsPerIdentity = new(1)
	// Both bounded pruning batches leave expired rows of this same owner.
	tx, err := s.writer.BeginTx(t.Context(), nil)
	requireOK(t, err)
	for i := range 2050 {
		row := settledObservation(s, "owner", i, "completed")
		row.Expires = s.options.Clock()
		_, err := tx.ExecContext(t.Context(), `INSERT INTO observations VALUES(?,?,?,?,?,?,?)`, row.ID, row.Owner, row.Status, row.Deadline.UTC().Format(timestampFormat), row.Expires.UTC().Format(timestampFormat), row.Revision, encode(row))
		requireOK(t, err)
	}
	requireOK(t, tx.Commit())
	requireOK(t, s.InsertObservation(t.Context(), budgetObservation(s, "owner", 2050)))
	assertObservationAccounting(t, s)
	requireObservationRefusal(t, s.InsertObservation(t.Context(), budgetObservation(s, "owner", 2051)), "Observation retention limit reached.")
	assertObservationAccounting(t, s)
}
