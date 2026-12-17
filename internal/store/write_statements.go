package store

import (
	"context"
	"database/sql/driver"
)

type groupSQLKey struct{}

type writerConnector struct {
	base driver.Driver
	dsn  string
}

func (c writerConnector) Driver() driver.Driver { return writerDriver{Driver: c.base} }
func (c writerConnector) Connect(ctx context.Context) (driver.Conn, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return c.Driver().Open(c.dsn)
}

type writerDriver struct{ driver.Driver }

func (d writerDriver) Open(dsn string) (driver.Conn, error) {
	conn, err := d.Driver.Open(dsn)
	if err != nil {
		return nil, err
	}
	return &writerConn{sqliteReaderConn: conn.(sqliteReaderConn)}, nil
}

// Only a grouped transaction shields running statements from interruption:
// SQLite interruption can roll back the whole transaction, not just a savepoint.
// database/sql still checks the caller context before each statement, and retain
// rolls back the canceled member before it can join the physical commit.
type writerConn struct {
	sqliteReaderConn
	grouped bool
}

func (c *writerConn) BeginTx(ctx context.Context, options driver.TxOptions) (driver.Tx, error) {
	tx, err := c.sqliteReaderConn.BeginTx(ctx, options)
	if err != nil {
		return nil, err
	}
	c.grouped, _ = ctx.Value(groupSQLKey{}).(bool)
	return writerTx{Tx: tx, conn: c}, nil
}

func (c *writerConn) statementContext(ctx context.Context) context.Context {
	if c.grouped {
		return context.WithoutCancel(ctx)
	}
	return ctx
}

func (c *writerConn) ExecContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	return c.sqliteReaderConn.ExecContext(c.statementContext(ctx), query, args)
}

func (c *writerConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	return c.sqliteReaderConn.(driver.QueryerContext).QueryContext(c.statementContext(ctx), query, args)
}

func (c *writerConn) Prepare(query string) (driver.Stmt, error) {
	return c.PrepareContext(context.Background(), query)
}

func (c *writerConn) PrepareContext(ctx context.Context, query string) (driver.Stmt, error) {
	stmt, err := c.sqliteReaderConn.PrepareContext(ctx, query)
	if err != nil {
		return nil, err
	}
	return writerStmt{sqliteReaderStmt: stmt.(sqliteReaderStmt), conn: c}, nil
}

type writerStmt struct {
	sqliteReaderStmt
	conn *writerConn
}

func (s writerStmt) ExecContext(ctx context.Context, args []driver.NamedValue) (driver.Result, error) {
	return s.sqliteReaderStmt.ExecContext(s.conn.statementContext(ctx), args)
}

func (s writerStmt) QueryContext(ctx context.Context, args []driver.NamedValue) (driver.Rows, error) {
	return s.sqliteReaderStmt.QueryContext(s.conn.statementContext(ctx), args)
}

type writerTx struct {
	driver.Tx
	conn *writerConn
}

func (tx writerTx) Commit() error {
	defer func() { tx.conn.grouped = false }()
	return tx.Tx.Commit()
}

func (tx writerTx) Rollback() error {
	defer func() { tx.conn.grouped = false }()
	return tx.Tx.Rollback()
}
