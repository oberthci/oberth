package store

import (
	"container/list"
	"context"
	"database/sql/driver"
	"errors"

	"modernc.org/sqlite"
)

const readerStatementLimit = 64

// Keep the driver's transaction, cancellation, health and native backup behavior.
type sqliteReaderConn interface {
	driver.Conn
	driver.ConnPrepareContext
	driver.ConnBeginTx
	driver.ExecerContext
	driver.Pinger
	driver.SessionResetter
	driver.Validator
	NewBackup(string) (*sqlite.Backup, error)
}

type sqliteReaderStmt interface {
	driver.Stmt
	driver.StmtQueryContext
	driver.StmtExecContext
}

type readerConnector struct {
	driver driver.Driver
	dsn    string
}

func (c readerConnector) Driver() driver.Driver { return c.driver }

func (c readerConnector) Connect(ctx context.Context) (driver.Conn, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	conn, err := c.driver.Open(c.dsn)
	if err != nil {
		return nil, err
	}
	return &readerConn{sqliteReaderConn: conn.(sqliteReaderConn), statements: make(map[string]*list.Element)}, nil
}

// database/sql serializes connection and statement methods on its connection lock.
// Only idle statements are cached: a lease lasts until database/sql closes its
// statement, after the last Rows closes. Nested queries cannot reuse an active VM.
type readerConn struct {
	sqliteReaderConn
	statements map[string]*list.Element
	idle       list.List
	closed     bool
}

func (*readerConn) QueryContext(context.Context, string, []driver.NamedValue) (driver.Rows, error) {
	// Let database/sql prepare and own the statement through the Rows lifetime.
	return nil, driver.ErrSkip
}

func (c *readerConn) Prepare(query string) (driver.Stmt, error) {
	return c.PrepareContext(context.Background(), query)
}

func (c *readerConn) PrepareContext(ctx context.Context, query string) (driver.Stmt, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if entry := c.statements[query]; entry != nil {
		c.idle.Remove(entry)
		delete(c.statements, query)
		return &readerStmt{sqliteReaderStmt: entry.Value.(*readerStmt).sqliteReaderStmt, conn: c, query: query}, nil
	}
	stmt, err := c.sqliteReaderConn.PrepareContext(ctx, query)
	if err != nil {
		return nil, err
	}
	return &readerStmt{sqliteReaderStmt: stmt.(sqliteReaderStmt), conn: c, query: query}, nil
}

func (c *readerConn) Close() error {
	c.closed = true
	var errs []error
	for _, entry := range c.statements {
		errs = append(errs, entry.Value.(*readerStmt).sqliteReaderStmt.Close())
	}
	clear(c.statements)
	c.idle.Init()
	return errors.Join(append(errs, c.sqliteReaderConn.Close())...)
}

type readerStmt struct {
	sqliteReaderStmt
	conn   *readerConn
	query  string
	failed bool
}

func (s *readerStmt) QueryContext(ctx context.Context, args []driver.NamedValue) (driver.Rows, error) {
	rows, err := s.sqliteReaderStmt.QueryContext(ctx, args)
	s.failed = s.failed || err != nil
	return rows, err
}

func (s *readerStmt) ExecContext(ctx context.Context, args []driver.NamedValue) (driver.Result, error) {
	result, err := s.sqliteReaderStmt.ExecContext(ctx, args)
	s.failed = s.failed || err != nil
	return result, err
}

func (s *readerStmt) Close() error {
	c := s.conn
	if c.closed || s.failed || c.statements[s.query] != nil {
		return s.sqliteReaderStmt.Close()
	}
	var err error
	if c.idle.Len() == readerStatementLimit {
		oldest := c.idle.Back()
		old := oldest.Value.(*readerStmt)
		delete(c.statements, old.query)
		c.idle.Remove(oldest)
		err = old.sqliteReaderStmt.Close()
	}
	c.statements[s.query] = c.idle.PushFront(s)
	return err
}
