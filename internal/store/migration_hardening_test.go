package store

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"fmt"
	"github.com/oberthci/oberth/internal/stateport"
	"strings"
	"testing"
)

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
	for _, number := range []int{22} {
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
