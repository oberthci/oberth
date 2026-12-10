package store

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"fmt"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type activityReadMeter struct{ rows, bytes atomic.Int64 }
type activityCostDriver struct {
	driver.Driver
	meter *activityReadMeter
}

func (d activityCostDriver) Open(dsn string) (driver.Conn, error) {
	c, e := d.Driver.Open(dsn)
	if e != nil {
		return nil, e
	}
	return activityCostConn{sqliteReaderConn: c.(sqliteReaderConn), meter: d.meter}, nil
}

type activityCostConn struct {
	sqliteReaderConn
	meter *activityReadMeter
}

func (c activityCostConn) QueryContext(ctx context.Context, q string, args []driver.NamedValue) (driver.Rows, error) {
	r, e := c.sqliteReaderConn.(driver.QueryerContext).QueryContext(ctx, q, args)
	if e != nil {
		return nil, e
	}
	if strings.Contains(q, "FROM promotions") || strings.Contains(q, "FROM publications") {
		return activityCostRows{Rows: r, meter: c.meter}, nil
	}
	return r, nil
}

type activityCostRows struct {
	driver.Rows
	meter *activityReadMeter
}

func (r activityCostRows) Next(v []driver.Value) error {
	e := r.Rows.Next(v)
	if e == nil {
		r.meter.rows.Add(1)
		for _, x := range v {
			switch x := x.(type) {
			case string:
				r.meter.bytes.Add(int64(len(x)))
			case []byte:
				r.meter.bytes.Add(int64(len(x)))
			}
		}
	}
	return e
}
func TestIssueAllActivitySharesEvidenceReadCost(t *testing.T) {
	s := testStore(t)
	r := atomicRepository(t, s)
	now := s.options.Clock().UTC()
	v, e := s.CreateIssue(t.Context(), stateport.Action{Actor: "worker"}, model.Issue{Title: "Unrelated branch", Kind: model.IssueManual, Upstream: r.Upstream, Repo: r.Canonical, Branch: "refs/heads/topic"})
	requireOK(t, e)
	meter := new(activityReadMeter)
	original, originalAudit := s.readers, s.auditReaders
	s.readers = sql.OpenDB(uncachedReaderConnector{readerConnector: readerConnector{driver: activityCostDriver{Driver: original.Driver(), meter: meter}, dsn: "file:" + s.path + "?mode=ro&_pragma=query_only(1)"}})
	s.auditReaders = s.readers
	t.Cleanup(func() { _ = s.readers.Close(); s.readers, s.auditReaders = original, originalAudit })
	seed := func(from, to int) {
		tx, e := s.writer.BeginTx(t.Context(), nil)
		requireOK(t, e)
		for i := from; i < to; i++ {
			id := fmt.Sprintf("history-%d", i)
			p := model.Promotion{ID: id, Repo: r.Canonical, SourceRef: "refs/heads/unrelated", Status: model.PromotionPassed, ResultSHA: id}
			_, e = tx.ExecContext(t.Context(), `INSERT INTO promotions(id,repo_id,revision,status,caller,value) VALUES(?,?,1,'passed','{}',?)`, id, r.ID, encode(p))
			requireOK(t, e)
			d := model.Publication{ID: id, Repo: r.Canonical, Ref: "refs/heads/unrelated", Status: model.PublicationDelivered, CreatedAt: now}
			_, e = tx.ExecContext(t.Context(), `INSERT INTO publications(id,repo_id,status,value) VALUES(?,?,'delivered',?)`, id, r.ID, encode(d))
			requireOK(t, e)
		}
		requireOK(t, tx.Commit())
	}
	q := stateport.IssueActivityQuery{All: true, Scope: stateport.IssueScope{Upstreams: []string{r.Canonical}}, IssueBranch: stateport.IssueBranch{IssueID: v.ID}, Since: now.Add(-time.Hour), Until: now}
	read := func(label string) int64 {
		meter.rows.Store(0)
		meter.bytes.Store(0)
		rows, e := s.IssueActivity(t.Context(), q)
		requireOK(t, e)
		t.Logf("%s: returned=%d delivery-source-rows=%d payload-bytes=%d", label, len(rows), meter.rows.Load(), meter.bytes.Load())
		return meter.rows.Load()
	}
	seed(0, 1000)
	// The ordinary issue delivery read already owns the repository projection.
	_, e = s.IssueDelivery(t.Context(), q.Scope, []int64{v.ID})
	requireOK(t, e)
	// The bounded delivery read may return while its shared refresh is running.
	s.issueEvidence.mu.Lock()
	run := s.issueEvidence.run
	s.issueEvidence.mu.Unlock()
	if run != nil {
		<-run.done
		requireOK(t, run.err)
	}
	small := read("1000 unrelated receipts/promotions, shared projection")
	large := read("unchanged refresh")
	again := read("second unchanged refresh")
	// An audited unrelated promotion advances the shared owner by one small row,
	// without re-reading any of the thousand existing records or their payloads.
	seedIssuePromotion(t, s, model.Promotion{ID: "incremental-unrelated", Repo: r.Canonical, SourceRef: "unrelated", ResultSHA: "incremental", Status: model.PromotionPassed})
	delta := read("audited unrelated promotion")
	if delta > 1 || meter.bytes.Load() > 1024 {
		t.Fatalf("incremental projection rereads history: rows=%d bytes=%d", delta, meter.bytes.Load())
	}
	if read("unchanged after audit") != 0 {
		t.Fatal("unchanged audit refresh rereads delivery sources")
	}

	if small != 0 || large != 0 || again != 0 {
		t.Fatalf("50-row response does not bound read work: small=%d large=%d refresh=%d", small, large, again)
	}
}
