package store

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestPayloadVacuumSpaceGuard(t *testing.T) {
	for _, location := range []string{"database", "temporary", "stat-failure"} {
		t.Run(location, func(t *testing.T) { testPayloadVacuumSpaceGuard(t, location) })
	}
}

func testPayloadVacuumSpaceGuard(t *testing.T, location string) {
	t.Helper()
	path, _ := migrationFixturePath(t, 17)
	path, err := filepath.EvalSymlinks(path)
	requireOK(t, err)
	db := pool(path, "rw", testOptions(), 1)
	defer func() { requireOK(t, db.Close()) }()
	execute(t, db, `CREATE TABLE spare(value BLOB); INSERT INTO spare VALUES(zeroblob(1048576)); DROP TABLE spare;`)
	var pages, unused, size int64
	requireOK(t, db.QueryRow(`PRAGMA page_count`).Scan(&pages))
	requireOK(t, db.QueryRow(`PRAGMA freelist_count`).Scan(&unused))
	requireOK(t, db.QueryRow(`PRAGMA page_size`).Scan(&size))
	needed := 2*(pages-unused)*size + (1 << 20)
	if unused == 0 {
		t.Fatal("fixture has no free pages")
	}
	temporary := t.TempDir()
	t.Setenv("SQLITE_TMPDIR", temporary)
	failedStat := errors.New("cannot measure free space")
	err = vacuumPayloads(t.Context(), db, func(directory string) (int64, error) {
		if location == "stat-failure" {
			return 0, failedStat
		}
		if location == "database" && directory == filepath.Dir(path) || location == "temporary" && directory == temporary {
			return needed - 1, nil
		}
		return math.MaxInt64, nil
	})
	var expectedCause error
	if location == "stat-failure" {
		expectedCause = failedStat
	}
	assertVacuumRefusal(t, err, needed, expectedCause)
	var after int64
	requireOK(t, db.QueryRow(`PRAGMA page_count`).Scan(&after))
	if after != pages {
		t.Fatal("refused VACUUM changed the database")
	}
	requireOK(t, checkProtocol(t.Context(), db, stateport.Options{Schema: 17, Protocol: testOptions().Protocol}))
	requireOK(t, vacuumPayloads(t.Context(), db, func(string) (int64, error) { return needed, nil }))
	requireOK(t, db.QueryRow(`PRAGMA page_count`).Scan(&after))
	if after >= pages {
		t.Fatal("successful VACUUM did not reclaim free pages")
	}
}

func assertVacuumRefusal(t *testing.T, err error, needed int64, cause error) {
	t.Helper()
	if err == nil {
		t.Fatal("VACUUM ran without sufficient measured space")
	}
	if cause != nil {
		if !errors.Is(err, cause) {
			t.Fatal(err)
		}
		return
	}
	requireCode(t, err, publicerr.Unavailable)
	if !strings.Contains(fmt.Sprint(err), fmt.Sprintf("required %d bytes", needed)) {
		t.Fatal("missing bytes needed", err)
	}
}

func TestGenericBatchMigrationResumesBetweenAtomicSteps(t *testing.T) {
	path, fixture := migrationFixturePath(t, 6)
	target := testMigrationTarget()
	target.number = 9
	target.baseline += `CREATE TABLE finished(value INTEGER);`
	target.migrations[8] = schemaMigration{baseline: baseline6 + migrationTable + migrationColumn, apply: func(ctx context.Context, tx *sql.Tx) error {
		var complete int
		if err := tx.QueryRowContext(ctx, `SELECT complete FROM migration_marker`).Scan(&complete); err != nil {
			return err
		}
		if complete != 2 {
			return errors.New("atomic step ran before batch finished")
		}
		_, err := tx.ExecContext(ctx, `CREATE TABLE finished(value INTEGER);`)
		return err
	}}
	calls := 0
	interrupted := errors.New("batch interrupted")
	step := target.migrations[7]
	step.batch = func(ctx context.Context, db *sql.DB) error {
		calls++
		if _, err := db.ExecContext(ctx, `UPDATE migration_marker SET complete=2`); err != nil {
			return err
		}
		if calls == 1 {
			return interrupted
		}
		return nil
	}
	target.migrations[7] = step
	_, err := open(t.Context(), path, testOptions(), target)
	if !errors.Is(err, interrupted) {
		t.Fatal("batch was not run", err)
	}
	db := pool(path, "ro", testOptions(), 1)
	requireOK(t, checkProtocol(t.Context(), db, stateport.Options{Schema: 7, Protocol: testOptions().Protocol}))
	requireOK(t, checkLayout(t.Context(), db, target.migrations[8].baseline))
	requireOK(t, db.Close())
	s, err := open(t.Context(), path, testOptions(), target)
	requireOK(t, err)
	assertMigrationRecords(t, s, fixture)
	requireOK(t, checkLayout(t.Context(), s.readers, target.baseline))
	requireOK(t, checkProtocol(t.Context(), s.readers, stateport.Options{Schema: 9, Protocol: testOptions().Protocol}))
	requireOK(t, s.Close())
	if calls != 2 {
		t.Fatal("batch did not resume", calls)
	}
}

type auditScanDriver struct {
	driver.Driver
	scans *int
}

func (d auditScanDriver) Open(dsn string) (driver.Conn, error) {
	c, err := d.Driver.Open(dsn)
	if err != nil {
		return nil, err
	}
	return auditScanConn{sqliteReaderConn: c.(sqliteReaderConn), scans: d.scans}, nil
}

type auditScanConn struct {
	sqliteReaderConn
	scans *int
}

func (c auditScanConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	if strings.Contains(query, "previous,hash FROM audit ORDER BY id") {
		*c.scans++
	}
	return c.sqliteReaderConn.(driver.QueryerContext).QueryContext(ctx, query, args)
}

func TestMigrationVerifiesSourceAndFinalAudit(t *testing.T) {
	for _, number := range []int{6, 17} {
		t.Run(fmt.Sprint(number), func(t *testing.T) {
			path, _ := migrationFixturePath(t, number)
			db := pool(path, "rw", testOptions(), 1)
			scans := 0
			measured := sql.OpenDB(uncachedReaderConnector{readerConnector: readerConnector{driver: auditScanDriver{Driver: db.Driver(), scans: &scans}, dsn: "file:" + path + "?mode=rw&_pragma=journal_mode(WAL)&_txlock=immediate"}})
			measured.SetMaxOpenConns(1)
			defer func() { requireOK(t, measured.Close()); requireOK(t, db.Close()) }()
			target := currentSchema()
			target.migrations[Schema] = schemaMigration{baseline: target.baseline, apply: func(ctx context.Context, tx *sql.Tx) error { _, err := tx.ExecContext(ctx, migrationTable); return err }}
			target.number = Schema + 1
			target.baseline += migrationTable
			requireOK(t, migrate(t.Context(), measured, testOptions().Protocol, target))
			if scans != 2 {
				t.Fatalf("full audit scans = %d, want 2", scans)
			}
			requireOK(t, checkProtocol(t.Context(), db, stateport.Options{Schema: Schema + 1, Protocol: testOptions().Protocol}))
		})
	}
}

func TestGenericBatchMigrationCanceledBeforeFinalTransaction(t *testing.T) {
	path, _ := migrationFixturePath(t, 6)
	target := testMigrationTarget()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	step := target.migrations[7]
	step.batch = func(context.Context, *sql.DB) error { cancel(); return nil }
	target.migrations[7] = step
	_, err := open(ctx, path, testOptions(), target)
	if !errors.Is(err, context.Canceled) {
		t.Fatal("cancellation was lost", err)
	}
	db := pool(path, "ro", testOptions(), 1)
	requireOK(t, checkProtocol(t.Context(), db, stateport.Options{Schema: 7, Protocol: testOptions().Protocol}))
	requireOK(t, db.Close())
	step.batch = func(context.Context, *sql.DB) error { return nil }
	target.migrations[7] = step
	s, err := open(t.Context(), path, testOptions(), target)
	requireOK(t, err)
	requireOK(t, checkProtocol(t.Context(), s.readers, stateport.Options{Schema: 8, Protocol: testOptions().Protocol}))
	requireOK(t, s.Close())
}
