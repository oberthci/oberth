package store

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"

	"github.com/oberthci/oberth/internal/stateport"
)

type groupProbe struct {
	commits   atomic.Int64
	begins    atomic.Int64
	before    func() error
	after     func() error
	member    func()
	statement func(string)
	sealed    func()
	query     func(string) error
}

type groupConnector struct {
	base  driver.Driver
	dsn   string
	probe *groupProbe
}

func (c groupConnector) Driver() driver.Driver { return c.base }
func (c groupConnector) Connect(context.Context) (driver.Conn, error) {
	conn, err := c.base.Open(c.dsn)
	if err != nil {
		return nil, err
	}
	return groupConn{Conn: conn, probe: c.probe}, nil
}

type groupConn struct {
	driver.Conn
	probe *groupProbe
}

func (c groupConn) BeginTx(ctx context.Context, o driver.TxOptions) (driver.Tx, error) {
	c.probe.begins.Add(1)
	tx, err := c.Conn.(driver.ConnBeginTx).BeginTx(ctx, o)
	if err != nil {
		return nil, err
	}
	return groupTx{Tx: tx, probe: c.probe}, nil
}

func (c groupConn) ExecContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	result, err := c.Conn.(driver.ExecerContext).ExecContext(ctx, query, args)
	c.probe.executed(query, err)
	return result, err
}

func (p *groupProbe) executed(query string, err error) {
	if p.statement != nil {
		p.statement(query)
	}
	if err == nil && query == "SAVEPOINT oberth_write_member" && p.member != nil {
		p.member()
	}
	if err == nil && query == "RELEASE oberth_write_member" && p.sealed != nil {
		p.sealed()
	}
}

func (c groupConn) PrepareContext(ctx context.Context, query string) (driver.Stmt, error) {
	stmt, err := c.Conn.(driver.ConnPrepareContext).PrepareContext(ctx, query)
	if err == nil && strings.Contains(query, "oberth_write_member") {
		return groupStatement{Stmt: stmt, probe: c.probe, query: query}, nil
	}
	return stmt, err
}

type groupStatement struct {
	driver.Stmt
	probe *groupProbe
	query string
}

func (s groupStatement) ExecContext(ctx context.Context, args []driver.NamedValue) (driver.Result, error) {
	result, err := s.Stmt.(driver.StmtExecContext).ExecContext(ctx, args)
	s.probe.executed(s.query, err)
	return result, err
}

func (c groupConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	if c.probe.query != nil {
		if err := c.probe.query(query); err != nil {
			return nil, err
		}
	}
	return c.Conn.(driver.QueryerContext).QueryContext(ctx, query, args)
}

type groupTx struct {
	driver.Tx
	probe *groupProbe
}

func (tx groupTx) Commit() error {
	tx.probe.commits.Add(1)
	if tx.probe.before != nil {
		if err := tx.probe.before(); err != nil {
			_ = tx.Rollback()
			return err
		}
	}
	if err := tx.Tx.Commit(); err != nil {
		return err
	}
	if tx.probe.after != nil {
		return tx.probe.after()
	}
	return nil
}
func groupFixture(t *testing.T) (*Store, *groupProbe) {
	t.Helper()
	s := testStore(t)
	s.stopUses()
	<-s.usesDone
	original := s.writer
	probe := &groupProbe{}
	db := sql.OpenDB(groupConnector{base: original.Driver(), dsn: "file:" + s.path + "?mode=rw&_txlock=immediate&_pragma=foreign_keys(1)", probe: probe})
	db.SetMaxOpenConns(1)
	s.writer = db
	var synchronous int
	requireOK(t, db.QueryRowContext(t.Context(), `PRAGMA synchronous`).Scan(&synchronous))
	if synchronous != 2 {
		t.Fatal("group fixture requires synchronous=FULL", synchronous)
	}
	previousProgress, previousTiming := s.progress, s.timing
	var err error
	s.progress, err = prepareProgressStatements(t.Context(), db)
	requireOK(t, err)
	s.timing, err = prepareTimingStatements(t.Context(), db, s.readers)
	requireOK(t, err)
	t.Cleanup(func() {
		requireOK(t, s.progress.close())
		requireOK(t, s.timing.close())
		s.progress, s.timing, s.writer = previousProgress, previousTiming, original
		requireOK(t, db.Close())
	})
	return s, probe
}
func groupInsert(ctx context.Context, tx *sql.Tx, id string) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO upstreams(name,org,kind,base_url,key_name) VALUES(?,?,'git','https://source.example','source')`, id, id)
	return databaseError(err)
}

func TestGroupCommitSharesDurableScope(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, p := groupFixture(t)
		started, resume, committing, release := make(chan struct{}), make(chan struct{}), make(chan struct{}), make(chan struct{})
		p.before = func() error { close(committing); <-release; return nil }
		results := make(chan error, 3)
		var bodies atomic.Int64
		changed := s.Subscribe(stateport.ChangeScope{All: true})
		defer changed.Close()
		write := func(id string, first bool) {
			results <- s.observe(t.Context(), func(tx *sql.Tx) error {
				if first {
					close(started)
					<-resume
				}
				bodies.Add(1)
				s.noteChange(stateport.Change{Upstream: id})
				return groupInsert(t.Context(), tx, id)
			})
		}
		go write("a", true)
		<-started
		go write("b", false)
		synctest.Wait()
		go write("c", false)
		synctest.Wait()
		close(resume)
		<-committing
		synctest.Wait()
		if got := bodies.Load(); got != 3 {
			t.Errorf("COMMIT began after %d bodies, want one group of 3", got)
		}
		select {
		case <-results:
			t.Error("success escaped before durable COMMIT")
		default:
		}
		select {
		case <-changed.C:
			t.Error("notification escaped before COMMIT")
		default:
		}
		var n int
		requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT count(*) FROM upstreams`).Scan(&n))
		if n != 0 {
			t.Error("uncommitted data visible", n)
		}
		// Allow the unmodified base's three commits to finish after the deciding assertion.
		p.before = nil
		close(release)
		for range 3 {
			requireOK(t, <-results)
		}
		if got := p.commits.Load(); got != 1 {
			t.Errorf("physical commits=%d want 1", got)
		}
		if !strings.Contains(s.Metrics(), "oberth_transaction_seconds_count 1\n") {
			t.Error("scope counted once per member", s.Metrics())
		}
		path, options := s.path, s.options
		requireOK(t, s.Close())
		reopened, err := Open(t.Context(), path, options)
		requireOK(t, err)
		defer func() { requireOK(t, reopened.Close()) }()
		requireOK(t, reopened.readers.QueryRowContext(t.Context(), `SELECT count(*) FROM upstreams WHERE name IN ('a','b','c')`).Scan(&n))
		if n != 3 {
			t.Error("acknowledged writes missing after reopen", strconv.Itoa(n))
		}
	})
}
