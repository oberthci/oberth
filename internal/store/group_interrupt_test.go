package store

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"strings"
	"testing"
	"testing/synctest"

	"modernc.org/sqlite"
)

//nolint:gochecknoglobals // Only the serial interruption test calls this SQL function.
var cancelGroupSQL func()

//nolint:gochecknoinits // Register the SQL callback before any connections open.
func init() {
	sqlite.MustRegisterScalarFunction("oberth_test_cancel_group_sql", 1, func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
		if args[0] == int64(2) {
			cancelGroupSQL()
		}
		return args[0], nil
	})
}

func TestGroupCommitInterruptedStatementKeepsNeighbors(t *testing.T) {
	for _, mode := range []string{"direct", "prepared", "query", "prepared query"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s, p := groupFixture(t)
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				called := false
				cancelGroupSQL = func() { called = true; cancel(); synctest.Wait() }
				defer func() { cancelGroupSQL = nil }()
				middle := func() error {
					return s.observe(ctx, func(tx *sql.Tx) error { return interruptedGroupSQL(ctx, tx, mode) })
				}
				out := finishGroup(t, startGroup(t, p, func() error { return groupMutation(s, "a") }, middle, func() error { return groupMutation(s, "c") }), 3)
				if !called || !errors.Is(out[1], context.Canceled) {
					t.Fatal("SQL did not cancel its caller", called, out)
				}
				if out[0] != nil || out[2] != nil {
					t.Fatalf("canceled statement failed neighbors: %v", out)
				}
				var names string
				requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT group_concat(name,',') FROM (SELECT name FROM upstreams ORDER BY name)`).Scan(&names))
				if names != "a,c" || p.commits.Load() != 1 {
					t.Fatal("member rollback lost neighbors", names, p.commits.Load())
				}
				requireOK(t, groupMutation(s, "next"))
			})
		})
	}
}

func interruptedGroupSQL(ctx context.Context, tx *sql.Tx, mode string) error {
	query := `WITH RECURSIVE n(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM n WHERE i<3)
INSERT INTO upstreams(name,org,kind,base_url,key_name)
SELECT 'b'||oberth_test_cancel_group_sql(i),'b'||i,'git','https://source.example','source' FROM n`
	if strings.Contains(mode, "query") {
		query += " RETURNING name"
	}
	if strings.Contains(mode, "prepared") {
		stmt, err := tx.PrepareContext(ctx, query)
		if err != nil {
			return databaseError(err)
		}
		defer func() { _ = stmt.Close() }()
		if strings.Contains(mode, "query") {
			rows, err := stmt.QueryContext(ctx)
			if rows != nil {
				_ = rows.Close()
			}
			return databaseError(err)
		}
		_, err = stmt.ExecContext(ctx)
		return databaseError(err)
	}
	if mode == "query" {
		rows, err := tx.QueryContext(ctx, query)
		if rows != nil {
			_ = rows.Close()
		}
		return databaseError(err)
	}
	_, err := tx.ExecContext(ctx, query)
	return databaseError(err)
}

func TestExclusiveWriteStillInterruptsRunningSQL(t *testing.T) {
	for _, mode := range []string{"direct", "prepared", "query", "prepared query"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s, _ := groupFixture(t)
				// Reuse a connection after a group so the control also checks scope cleanup.
				requireOK(t, groupMutation(s, "a"))
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				cancelGroupSQL = func() { cancel(); synctest.Wait() }
				defer func() { cancelGroupSQL = nil }()
				// Keep transaction lifetime separate so the test observes SQL interruption.
				tx, done, err := s.beginWrite(t.Context())
				requireOK(t, err)
				defer done()
				if err = interruptedGroupSQL(ctx, tx, mode); !errors.Is(err, context.Canceled) {
					t.Fatal("exclusive statement lost cancellation", err)
				}
			})
		})
	}
}
