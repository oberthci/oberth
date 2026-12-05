package store

import (
	"path/filepath"
	"sync/atomic"
	"testing"
)

func TestReadStatementObserverCountsQueriesAndTransactions(t *testing.T) {
	var calls atomic.Int64
	options := testOptions()
	options.ReadStatement = func() { calls.Add(1) }
	s, e := Create(t.Context(), filepath.Join(t.TempDir(), "observed.sqlite"), options)
	requireOK(t, e)
	defer func() { requireOK(t, s.Close()) }()
	calls.Store(0)
	var value int
	requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT 1`).Scan(&value))
	tx, e := s.readers.BeginTx(t.Context(), nil)
	requireOK(t, e)
	requireOK(t, tx.QueryRowContext(t.Context(), `SELECT 1`).Scan(&value))
	requireOK(t, tx.Rollback())
	_, e = s.readers.ExecContext(t.Context(), `PRAGMA query_only(1)`)
	requireOK(t, e)
	if calls.Load() != 5 {
		t.Fatal("statement observer missed or doubled a SQL call", calls.Load())
	}
}
