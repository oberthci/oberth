package store

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/oberthci/oberth/internal/stateport"
)

type statementMeter struct{ prepares, closes, queries, controls, decoded, returned atomic.Int64 }

type meteredReaderDriver struct {
	driver.Driver
	meter *statementMeter
}

func (d meteredReaderDriver) Open(dsn string) (driver.Conn, error) {
	c, err := d.Driver.Open(dsn)
	if err != nil {
		return nil, err
	}
	return meteredReaderConn{sqliteReaderConn: c.(sqliteReaderConn), meter: d.meter}, nil
}

type meteredReaderConn struct {
	sqliteReaderConn
	meter *statementMeter
}

func (c meteredReaderConn) PrepareContext(ctx context.Context, query string) (driver.Stmt, error) {
	c.meter.prepares.Add(1)
	s, err := c.sqliteReaderConn.PrepareContext(ctx, query)
	if err != nil {
		return nil, err
	}
	return meteredReaderStmt{sqliteReaderStmt: s.(sqliteReaderStmt), meter: c.meter, projection: strings.Contains(query, " AS advice_body")}, nil
}

func (c meteredReaderConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	// The native one-shot QueryContext prepares one VM on every call.
	c.meter.prepares.Add(1)
	c.meter.queries.Add(1)
	rows, err := c.sqliteReaderConn.(driver.QueryerContext).QueryContext(ctx, query, args)
	return meteredProjectionRows(rows, err, strings.Contains(query, " AS advice_body"), c.meter)
}

// Transaction control is metered separately from data queries for server costs.
func (c meteredReaderConn) BeginTx(ctx context.Context, o driver.TxOptions) (driver.Tx, error) {
	tx, err := c.sqliteReaderConn.BeginTx(ctx, o)
	c.meter.controls.Add(1)
	if err != nil {
		return nil, err
	}
	return meteredReaderTx{Tx: tx, meter: c.meter}, nil
}

type meteredReaderTx struct {
	driver.Tx
	meter *statementMeter
}

func (tx meteredReaderTx) Commit() error   { tx.meter.controls.Add(1); return tx.Tx.Commit() }
func (tx meteredReaderTx) Rollback() error { tx.meter.controls.Add(1); return tx.Tx.Rollback() }

type meteredReaderStmt struct {
	projection bool
	sqliteReaderStmt
	meter *statementMeter
}

func (s meteredReaderStmt) QueryContext(ctx context.Context, args []driver.NamedValue) (driver.Rows, error) {
	s.meter.queries.Add(1)
	rows, err := s.sqliteReaderStmt.QueryContext(ctx, args)
	return meteredProjectionRows(rows, err, s.projection, s.meter)
}

func (s meteredReaderStmt) Close() error {
	s.meter.closes.Add(1)
	return s.sqliteReaderStmt.Close()
}

func meteredReaders(s *Store, cached bool) (*sql.DB, *statementMeter) {
	meter := new(statementMeter)
	d := meteredReaderDriver{Driver: s.readers.Driver(), meter: meter}
	connector := readerConnector{driver: d, dsn: "file:" + s.path + "?mode=ro&_pragma=query_only(1)"}
	if !cached {
		return sql.OpenDB(uncachedReaderConnector{readerConnector: connector}), meter
	}
	return sql.OpenDB(connector), meter
}

type uncachedReaderConnector struct{ readerConnector }

func (c uncachedReaderConnector) Connect(ctx context.Context) (driver.Conn, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return c.driver.Open(c.dsn)
}

func TestReaderStatementsReuseBoundAndClose(t *testing.T) {
	s := testStore(t)
	db, meter := meteredReaders(s, true)
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	t.Cleanup(func() { requireOK(t, db.Close()) })
	read := func(query string, args ...any) {
		t.Helper()
		var value int
		requireOK(t, db.QueryRowContext(t.Context(), query, args...).Scan(&value))
		if value != 7 {
			t.Fatal("statement reused a previous binding", value)
		}
	}
	for range 3 {
		read("SELECT ?", 7)
	}
	if got := meter.prepares.Load(); got != 1 {
		t.Fatal("hot SQL was prepared again", got)
	}
	// Different SQL text is never conflated, even with identical results.
	for i := range readerStatementLimit + 5 {
		read(fmt.Sprintf("SELECT 7 /* %d */", i))
		if got := meter.prepares.Load() - meter.closes.Load(); got > readerStatementLimit {
			t.Fatal("statement cache exceeded its bound", got)
		}
	}
	if got := meter.prepares.Load() - meter.closes.Load(); got != readerStatementLimit {
		t.Fatal("cache did not retain the bounded working set", got)
	}
	before := meter.prepares.Load()
	read("SELECT ?", 7)
	if meter.prepares.Load() != before+1 {
		t.Fatal("oldest statement was not evicted")
	}
	// Force physical retirement while the pool remains open, then reopen.
	db.SetMaxIdleConns(0)
	if meter.prepares.Load() != meter.closes.Load() {
		t.Fatal("connection close retained compiled statements", meter.prepares.Load(), meter.closes.Load())
	}
	db.SetMaxIdleConns(1)
	read("SELECT ?", 7)
	requireOK(t, db.Close())
	if meter.prepares.Load() != meter.closes.Load() {
		t.Fatal("pool close retained compiled statements")
	}
}

func TestReaderStatementsActiveRowsAndSnapshot(t *testing.T) {
	s := testStore(t)
	_, err := s.writer.ExecContext(t.Context(), `CREATE TABLE cache_snapshot(value INTEGER); INSERT INTO cache_snapshot VALUES(1),(2)`)
	requireOK(t, err)
	db, meter := meteredReaders(s, true)
	t.Cleanup(func() { requireOK(t, db.Close()) })
	db.SetMaxOpenConns(1)
	tx, err := db.BeginTx(t.Context(), &sql.TxOptions{ReadOnly: true})
	requireOK(t, err)
	defer func() { _ = tx.Rollback() }()
	const query = `SELECT value FROM cache_snapshot ORDER BY value`
	rows, err := tx.QueryContext(t.Context(), query)
	requireOK(t, err)
	defer func() { _ = rows.Close() }()
	if !rows.Next() {
		t.Fatal("snapshot has no first row")
	}
	var got int
	requireOK(t, rows.Scan(&got))
	_, err = s.writer.ExecContext(t.Context(), `INSERT INTO cache_snapshot VALUES(3)`)
	requireOK(t, err)
	// The same SQL on the same connection needs a separate VM while rows is active.
	other, err := tx.QueryContext(t.Context(), query)
	requireOK(t, err)
	count := 0
	for other.Next() {
		count++
	}
	requireOK(t, other.Err())
	requireOK(t, other.Close())
	if count != 2 || meter.prepares.Load() != 2 {
		t.Fatal("nested query reused active VM or changed snapshot", count, meter.prepares.Load())
	}
	for want := 2; rows.Next(); want++ {
		requireOK(t, rows.Scan(&got))
		if got != want {
			t.Fatal("nested query reset active rows", got, want)
		}
	}
	requireOK(t, rows.Err())
	requireOK(t, rows.Close())
	requireOK(t, tx.Rollback())
	if meter.closes.Load() != 1 {
		t.Fatal("duplicate active SQL retained multiple idle statements")
	}
	for range 2 {
		rows, err := db.QueryContext(t.Context(), query)
		requireOK(t, err)
		count = 0
		for rows.Next() {
			count++
		}
		requireOK(t, rows.Err())
		requireOK(t, rows.Close())
		if count != 3 || meter.prepares.Load() != 2 {
			t.Fatal("reused statement missed commit or prepared again", count, meter.prepares.Load())
		}
	}
}

func TestReaderStatementsSchemaChange(t *testing.T) {
	s := testStore(t)
	_, err := s.writer.ExecContext(t.Context(), `CREATE TABLE cache_schema(value INTEGER); INSERT INTO cache_schema VALUES(1)`)
	requireOK(t, err)
	db, meter := meteredReaders(s, true)
	t.Cleanup(func() { requireOK(t, db.Close()) })
	db.SetMaxOpenConns(1)
	const query = `SELECT * FROM cache_schema`
	var old int
	requireOK(t, db.QueryRowContext(t.Context(), query).Scan(&old))
	_, err = s.writer.ExecContext(t.Context(), `ALTER TABLE cache_schema ADD COLUMN added TEXT NOT NULL DEFAULT 'fresh'`)
	requireOK(t, err)
	var added string
	requireOK(t, db.QueryRowContext(t.Context(), query).Scan(&old, &added))
	if old != 1 || added != "fresh" || meter.prepares.Load() != 1 {
		t.Fatal("native schema recompilation lost values or bypassed cache", old, added, meter.prepares.Load())
	}
	_, err = s.writer.ExecContext(t.Context(), `DROP TABLE cache_schema`)
	requireOK(t, err)
	if err := db.QueryRowContext(t.Context(), query).Scan(&old, &added); err == nil {
		t.Fatal("dropped schema served stale results")
	}
	if meter.closes.Load() != 1 {
		t.Fatal("failed schema statement remained cached")
	}
	_, err = s.writer.ExecContext(t.Context(), `CREATE TABLE cache_schema(value TEXT); INSERT INTO cache_schema VALUES('replacement')`)
	requireOK(t, err)
	var replacement string
	requireOK(t, db.QueryRowContext(t.Context(), query).Scan(&replacement))
	if replacement != "replacement" || meter.prepares.Load() != 2 {
		t.Fatal("recreated schema did not prepare afresh", replacement, meter.prepares.Load())
	}
}

func TestReaderStatementsConcurrentAndCancelled(t *testing.T) {
	s := testStore(t)
	db, _ := meteredReaders(s, true)
	t.Cleanup(func() { requireOK(t, db.Close()) })
	db.SetMaxOpenConns(4)
	db.SetMaxIdleConns(4)
	var wg sync.WaitGroup
	for worker := range 12 {
		wg.Go(func() {
			for i := range 40 {
				want := worker*100 + i
				var got int
				if err := db.QueryRowContext(t.Context(), `SELECT ?`, want).Scan(&got); err != nil || got != want {
					t.Error("concurrent binding crossed readers", got, want, err)
					return
				}
			}
		})
	}
	wg.Wait()
	db.SetMaxOpenConns(1)
	ctx, cancel := context.WithCancel(t.Context())
	rows, err := db.QueryContext(ctx, `WITH RECURSIVE n(i) AS (VALUES(0) UNION ALL SELECT i+1 FROM n WHERE i<1000000) SELECT i FROM n`)
	requireOK(t, err)
	cancel()
	requireOK(t, rows.Close())
	var got int
	if err := db.QueryRowContext(ctx, `SELECT ?`, 99).Scan(&got); !errors.Is(err, context.Canceled) {
		t.Fatal("cancelled reader ignored its context", err)
	}
	requireOK(t, db.QueryRowContext(t.Context(), `SELECT ?`, 42).Scan(&got))
	if got != 42 || db.Stats().InUse != 0 {
		t.Fatal("cancelled reader did not release its connection", got, db.Stats())
	}
}

func TestReaderStatementsHotPaths(t *testing.T) {
	s := testStore(t)
	r, _ := accepted(t, s, "cached-hot-paths")
	s.readers.SetMaxOpenConns(1)
	for _, read := range []struct {
		name string
		call func() error
	}{
		{"events_wait", func() error { _, err := s.Events(t.Context(), stateport.EventFilter{Limit: 20}); return err }},
		{"run_get", func() error { _, err := s.Run(t.Context(), r.ID); return err }},
		{"run_list", func() error { _, err := s.Runs(t.Context(), stateport.RunFilter{Limit: 20}); return err }},
		{"catalogue", func() error { _, err := s.RepositoryScope(t.Context(), []string{"origin"}); return err }},
	} {
		t.Run(read.name, func(t *testing.T) {
			requireOK(t, read.call())
			conn, err := s.readers.Conn(t.Context())
			requireOK(t, err)
			requireOK(t, conn.Raw(func(raw any) error {
				c, ok := raw.(*readerConn)
				if !ok || len(c.statements) == 0 {
					t.Fatal("production hot path bypassed statement cache")
				}
				c.sqliteReaderConn = meteredReaderConn{sqliteReaderConn: c.sqliteReaderConn, meter: new(statementMeter)}
				return nil
			}))
			requireOK(t, conn.Close())
			requireOK(t, read.call())
			conn, err = s.readers.Conn(t.Context())
			requireOK(t, err)
			requireOK(t, conn.Raw(func(raw any) error {
				c := raw.(*readerConn)
				metered := c.sqliteReaderConn.(meteredReaderConn)
				if got := metered.meter.prepares.Load(); got != 0 {
					t.Fatal("production hot path prepared warm SQL", got)
				}
				c.sqliteReaderConn = metered.sqliteReaderConn
				return nil
			}))
			requireOK(t, conn.Close())
		})
	}
}

// Count rows entering the JSON decoder, not a timing-dependent estimate.
func meteredProjectionRows(rows driver.Rows, err error, projection bool, meter *statementMeter) (driver.Rows, error) {
	if err != nil {
		return rows, err
	}
	return projectionRows{Rows: rows, meter: meter, projection: projection}, nil
}

type projectionRows struct {
	projection bool
	driver.Rows
	meter *statementMeter
}

func (r projectionRows) Next(values []driver.Value) error {
	err := r.Rows.Next(values)
	if err == nil {
		r.meter.returned.Add(1)
		if r.projection {
			r.meter.decoded.Add(1)
		}
	}
	return err
}
