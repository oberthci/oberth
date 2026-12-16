package store

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"github.com/oberthci/oberth/internal/publicerr"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

// This probe delegates to SQLite, including its real transactions and triggers.
// Pause on record 1 and 1,000 in either staged or old live per-record insertion.
type importBatchProbe struct {
	records, commits                             atomic.Int64
	first, midpoint, resumeFirst, resumeMidpoint chan struct{}
	fail                                         bool
	afterCommit                                  func() error
	cleanupError                                 error
}
type importBatchConnector struct {
	driver driver.Driver
	dsn    string
	probe  *importBatchProbe
}

func (c importBatchConnector) Driver() driver.Driver { return c.driver }
func (c importBatchConnector) Connect(context.Context) (driver.Conn, error) {
	conn, err := c.driver.Open(c.dsn)
	if err != nil {
		return nil, err
	}
	return importBatchConn{Conn: conn, probe: c.probe}, nil
}

type importBatchConn struct {
	driver.Conn
	probe *importBatchProbe
}

func (c importBatchConn) BeginTx(ctx context.Context, o driver.TxOptions) (driver.Tx, error) {
	tx, err := c.Conn.(driver.ConnBeginTx).BeginTx(ctx, o)
	if err != nil {
		return nil, err
	}
	return importBatchTx{Tx: tx, probe: c.probe}, nil
}
func (c importBatchConn) ExecContext(ctx context.Context, q string, args []driver.NamedValue) (driver.Result, error) {
	result, err := c.Conn.(driver.ExecerContext).ExecContext(ctx, q, args)
	if strings.HasPrefix(q, "DROP TABLE IF EXISTS temp.import_") {
		return result, errors.Join(err, c.probe.cleanupError)
	}
	record := strings.HasPrefix(q, "INSERT INTO temp.import_") || strings.HasPrefix(q, "INSERT INTO issues(") && strings.Contains(q, "VALUES(")
	if err == nil && record {
		switch c.probe.records.Add(1) {
		case 1:
			if c.probe.first != nil {
				close(c.probe.first)
				<-c.probe.resumeFirst
			}
		case 1000:
			if c.probe.midpoint != nil {
				close(c.probe.midpoint)
				<-c.probe.resumeMidpoint
			}
			if c.probe.fail {
				return nil, errors.New("injected halfway insert failure")
			}
		}
	}
	return result, err
}
func (c importBatchConn) QueryContext(ctx context.Context, q string, args []driver.NamedValue) (driver.Rows, error) {
	return c.Conn.(driver.QueryerContext).QueryContext(ctx, q, args)
}

type importBatchTx struct {
	driver.Tx
	probe *importBatchProbe
}

func (tx importBatchTx) Commit() error {
	err := tx.Tx.Commit()
	if err == nil {
		tx.probe.commits.Add(1)
		if tx.probe.afterCommit != nil {
			err = tx.probe.afterCommit()
		}
	}
	return err
}
func probeImportBatches(t *testing.T, s *Store, probe *importBatchProbe) {
	t.Helper()
	s.stopUses()
	<-s.usesDone
	original := s.writer
	db := sql.OpenDB(importBatchConnector{driver: original.Driver(), dsn: "file:" + s.path + "?mode=rw&_txlock=immediate&_pragma=foreign_keys(1)", probe: probe})
	db.SetMaxOpenConns(1)
	restore := bindTestWriter(t, s, db)
	t.Cleanup(func() { restore(); requireOK(t, db.Close()) })
}

func TestIssueImportWriterBetweenBatches(t *testing.T) {
	s := testStore(t)
	a := importAdmin()
	edit, err := s.CreateIssue(t.Context(), a, model.Issue{Kind: model.IssueManual, Title: "edit me"})
	requireOK(t, err)
	closeMe, err := s.CreateIssue(t.Context(), a, model.Issue{Kind: model.IssueManual, Title: "close me"})
	requireOK(t, err)
	probe := &importBatchProbe{first: make(chan struct{}), midpoint: make(chan struct{}), resumeFirst: make(chan struct{}), resumeMidpoint: make(chan struct{})}
	probeImportBatches(t, s, probe)
	// Deadlines bound real SQLite contention, not import throughput assertions.
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	imported := make(chan error, 1)
	q := importReleaseBatch(2000)
	watch := s.Subscribe(stateport.ChangeScope{Repositories: []string{"origin/team/repo"}, Upstreams: []string{"origin"}})
	defer watch.Close()
	go func() { _, err := s.ImportIssues(ctx, a, q); imported <- err }()
	var firstOnce, midpointOnce sync.Once
	resumeFirst := func() { firstOnce.Do(func() { close(probe.resumeFirst) }) }
	resumeMidpoint := func() { midpointOnce.Do(func() { close(probe.resumeMidpoint) }) }
	defer resumeFirst()
	defer resumeMidpoint()
	select {
	case <-probe.first:
	case <-ctx.Done():
		t.Fatal("first record", ctx.Err())
	}
	started := make(chan struct{}, 2)
	updated, closed := make(chan error, 1), make(chan error, 1)
	go func() {
		started <- struct{}{}
		_, err := s.UpdateIssue(ctx, a, model.IssuePatch{ID: edit.ID, Title: new("concurrent edit")})
		updated <- err
	}()
	go func() {
		started <- struct{}{}
		closed <- s.CloseIssue(ctx, a, stateport.IssueClose{ID: closeMe.ID, Revision: closeMe.Revision})
	}()
	<-started
	<-started
	resumeFirst()
	select {
	case <-probe.midpoint:
	case <-ctx.Done():
		t.Fatal("midpoint", ctx.Err())
	}
	// Both mutations must finish while import is paused with 1,000 records left.
	updateErr, closeErr := <-updated, <-closed
	commits := probe.commits.Load()
	n, _, seq := issueImportRows(t, s)
	assertHint(t, watch, false)
	resumeMidpoint()
	importErr := <-imported
	if updateErr != nil || closeErr != nil {
		t.Fatalf("writer retained across batches: update=%v close=%v commits=%d", updateErr, closeErr, commits)
	}
	requireOK(t, importErr)
	if commits < 3 || n != 2 || seq != 2 {
		t.Fatalf("partial publication: commits=%d issues=%d sequence=%d", commits, n, seq)
	}
	assertHint(t, watch, true)
	assertImportConcurrentChanges(t, s, q, [2]int64{edit.ID, closeMe.ID})
	assertHint(t, watch, false)
	t.Logf("midpoint: records=1000 committed_transactions=%d; concurrent update and close finished; imported issues invisible", commits)
}

func assertImportConcurrentChanges(t *testing.T, s *Store, q stateport.IssueImport, ids [2]int64) {
	t.Helper()
	a := importAdmin()
	replay, err := s.ImportIssues(t.Context(), a, q)
	requireOK(t, err)
	got, err := s.Issue(t.Context(), ids[0])
	requireOK(t, err)
	ended, err := s.Issue(t.Context(), ids[1])
	requireOK(t, err)
	if !replay.AlreadyImported || got.Title != "concurrent edit" || ended.State != model.IssueClosed {
		t.Fatal("concurrent changes or replay lost")
	}
}

func TestIssueImportBatchesRollbackAndRetry(t *testing.T) {
	for _, staging := range []bool{true, false} {
		t.Run(map[bool]string{true: "staging", false: "publication"}[staging], func(t *testing.T) { checkImportBatchRollback(t, staging) })
	}
}

func checkImportBatchRollback(t *testing.T, staging bool) {
	t.Helper()
	s := testStore(t)
	probe := &importBatchProbe{fail: staging}
	probeImportBatches(t, s, probe)
	if !staging {
		_, err := s.writer.Exec(`CREATE TRIGGER fail_half BEFORE INSERT ON issues WHEN (SELECT count(*) FROM issues)=1000 BEGIN SELECT RAISE(ABORT,'half publication'); END`)
		requireOK(t, err)
	}
	q := importReleaseBatch(2000)
	_, failure := s.ImportIssues(t.Context(), importAdmin(), q)
	if failure == nil {
		t.Fatal("halfway failure accepted")
	}
	if !staging && !strings.Contains(strings.Join(publicerr.Classify(failure).Context, " "), "line 1002, issue 1050") {
		t.Fatal("failure lost source location", failure)
	}
	n, audits, seq := issueImportRows(t, s)
	if n != 0 || audits != 0 || seq != 0 {
		t.Fatal("failed import leaked live state", n, audits, seq)
	}
	var stages int
	requireOK(t, s.writer.QueryRow(`SELECT count(*) FROM sqlite_temp_master WHERE name LIKE 'import_%'`).Scan(&stages))
	if stages != 0 {
		t.Fatal("failed import retained staging table", stages)
	}
	if !staging {
		_, err := s.writer.Exec(`DROP TRIGGER fail_half`)
		requireOK(t, err)
	}
	assertImportBatchRetry(t, s, q)
}

func assertImportBatchRetry(t *testing.T, s *Store, q stateport.IssueImport) {
	t.Helper()
	_, err := s.ImportIssues(t.Context(), importAdmin(), q)
	requireOK(t, err)
	replay, err := s.ImportIssues(t.Context(), importAdmin(), q)
	requireOK(t, err)
	n, audits, seq := issueImportRows(t, s)
	if !replay.AlreadyImported || n != 2000 || audits != 1 || seq != 2049 {
		t.Fatal("retry/replay lost immutable set", replay, n, audits, seq)
	}
}
