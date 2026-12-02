package store

import (
	"database/sql"
	"testing"
)

func TestReaderStatementsFailedBindingReleasesConnection(t *testing.T) {
	s := testStore(t)
	db, meter := meteredReaders(s, true)
	t.Cleanup(func() { requireOK(t, db.Close()) })
	db.SetMaxOpenConns(1)
	const query = `SELECT $first,$second`
	var first, second string
	if err := db.QueryRowContext(t.Context(), query, sql.Named("first", "partial")).Scan(&first, &second); err == nil {
		t.Fatal("missing binding unexpectedly succeeded")
	}
	if meter.closes.Load() != 1 || db.Stats().InUse != 0 {
		t.Fatal("binding failure retained a statement or connection", meter.closes.Load(), db.Stats())
	}
	for _, value := range []string{"fresh", "another"} {
		requireOK(t, db.QueryRowContext(t.Context(), query, sql.Named("first", value), sql.Named("second", "complete")).Scan(&first, &second))
		if first != value || second != "complete" {
			t.Fatal("failed binding leaked into the next query", first, second)
		}
	}
	if meter.prepares.Load() != 2 {
		t.Fatal("failed statement was reused or healthy statement discarded", meter.prepares.Load())
	}
}

func TestReaderStatementsCloseWaitsForRows(t *testing.T) {
	s := testStore(t)
	db, meter := meteredReaders(s, true)
	t.Cleanup(func() { requireOK(t, db.Close()) })
	db.SetMaxOpenConns(1)
	stmt, err := db.PrepareContext(t.Context(), `SELECT ? UNION ALL SELECT ?`)
	requireOK(t, err)
	t.Cleanup(func() { requireOK(t, stmt.Close()) })
	rows, err := stmt.QueryContext(t.Context(), 17, 29)
	requireOK(t, err)
	defer func() { _ = rows.Close() }()
	requireOK(t, db.Close())
	for _, want := range []int{17, 29} {
		if !rows.Next() {
			t.Fatal("pool close retired an active statement", rows.Err())
		}
		var got int
		requireOK(t, rows.Scan(&got))
		if got != want {
			t.Fatal("pool close changed pending rows", got, want)
		}
	}
	requireOK(t, rows.Close())
	requireOK(t, stmt.Close())
	if meter.prepares.Load() != meter.closes.Load() {
		t.Fatal("pool shutdown retained a leased statement", meter.prepares.Load(), meter.closes.Load())
	}
}
