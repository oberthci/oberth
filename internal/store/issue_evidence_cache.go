package store

import (
	"context"
	"database/sql"
	"errors"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/oberthci/oberth/internal/model"
)

// evidenceAuditGap bounds the audit rows one refresh inspects; past it the
// promotion and publication tables are cheaper to read again.
const evidenceAuditGap = 1 << 16

// repositoryEvidence is immutable and independent of scope and issue floors.
// It is exact for every snapshot from its last evidence write to its head.
type repositoryEvidence struct {
	since, head int64
	loaded      map[string]bool
	dates       map[string]map[string]deliveryDate
	history     map[string]map[string][]model.IssueActivity
}

// evidenceState is the passed promotion graph and the delivery receipts of
// the loaded repositories at one audit head. Only the running refresh has it.
type evidenceState struct {
	since, head int64
	loaded      map[string]bool
	promotions  map[string]*deliveryPromotion
	receipts    map[string]deliveryReceipt
	// pending lists, by promotion, the receipts that precede its record.
	pending map[string][]string
}

type evidenceRun struct {
	done chan struct{}
	err  error
}

// issueEvidence shares one refresh among readers. A refresh outlives the
// reader that started it, so work past a reader's budget is not repeated.
type issueEvidence struct {
	ctx    context.Context
	mu     sync.Mutex
	closed bool
	value  *repositoryEvidence
	wanted map[string]bool
	run    *evidenceRun
	state  evidenceState
}

func (s *Store) snapshotEvidence(ctx context.Context, tx *sql.Tx, repos []string) (map[string]map[string]deliveryDate, error) {
	v, err := s.snapshotRepositoryEvidence(ctx, tx, repos)
	if v == nil {
		return nil, err
	}
	return v.dates, err
}

func (s *Store) snapshotRepositoryEvidence(ctx context.Context, tx *sql.Tx, repos []string) (*repositoryEvidence, error) {
	if len(repos) == 0 {
		return nil, nil
	}
	var head int64
	if err := tx.QueryRowContext(ctx, `SELECT id FROM audit_head WHERE singleton=1`).Scan(&head); err != nil {
		return nil, err
	}
	c := &s.issueEvidence
	for {
		c.mu.Lock()
		v := c.value
		c.mu.Unlock()
		if v != nil && head < v.since {
			// A snapshot older than the cached evidence reads its own.
			old := evidenceState{}
			err := old.load(ctx, tx, nil, repos)
			return old.projection(), err
		}
		if v.holds(repos) {
			if current, err := c.current(ctx, tx, v, head); err != nil {
				return nil, err
			} else if current {
				return v, nil
			}
		}
		run := s.refreshEvidence(repos) //nolint:contextcheck // The refresh outlives the reader that starts it.
		select {
		case <-run.done:
			if run.err != nil {
				return nil, run.err
			}
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

func (v *repositoryEvidence) holds(repos []string) bool {
	return v != nil && !slices.ContainsFunc(repos, func(repo string) bool { return !v.loaded[repo] })
}

// current reports whether v is exact for a snapshot at head: no promotion or
// publication was written between them. It inspects at most evidenceAuditGap
// audit rows.
func (c *issueEvidence) current(ctx context.Context, tx *sql.Tx, v *repositoryEvidence, head int64) (bool, error) {
	if head <= v.head || head-v.head > evidenceAuditGap {
		return head <= v.head, nil
	}
	var changed bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM audit WHERE id>? AND id<=? AND resource_type IN ('promotion','publication'))`, v.head, head).Scan(&changed)
	if err != nil || changed {
		return false, err
	}
	c.witness(v, head)
	return true, nil
}

// witness records that no evidence changed up to a later audit head.
func (c *issueEvidence) witness(v *repositoryEvidence, head int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.value != v || c.run != nil {
		return
	}
	if c.state.head == v.head {
		c.state.head = head
	}
	c.value = &repositoryEvidence{since: v.since, head: head, loaded: v.loaded, dates: v.dates, history: v.history}
}

// refreshEvidence joins the running refresh or starts one. Repositories asked
// for while one runs are loaded by the next.
func (s *Store) refreshEvidence(repos []string) *evidenceRun {
	c := &s.issueEvidence
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.wanted == nil {
		c.wanted = map[string]bool{}
	}
	for _, repo := range repos {
		c.wanted[repo] = true
	}
	if c.run != nil {
		return c.run
	}
	r := &evidenceRun{done: make(chan struct{})}
	if c.closed {
		r.err = context.Canceled
		close(r.done)
		return r
	}
	c.run = r
	wanted := slices.Collect(maps.Keys(c.wanted))
	go func() {
		value, err := s.readEvidence(wanted)
		c.mu.Lock()
		if err != nil {
			c.state = evidenceState{}
		} else {
			c.value = value
		}
		r.err, c.run = err, nil
		c.mu.Unlock()
		close(r.done)
	}()
	return r
}

// stop ends the running refresh and waits for it; no other starts.
func (c *issueEvidence) stop() {
	c.mu.Lock()
	c.closed = true
	r := c.run
	c.mu.Unlock()
	if r != nil {
		<-r.done
	}
}

// readEvidence advances the state to the current audit head on its own
// connection: it applies the promotions and publications that new audit rows
// name, loads repositories seen for the first time, and starts over when the
// state is absent or too far behind.
func (s *Store) readEvidence(wanted []string) (*repositoryEvidence, error) {
	c := &s.issueEvidence
	ctx := c.ctx
	tx, err := s.auditReaders.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, databaseError(err)
	}
	defer func() { _ = tx.Rollback() }()
	var head int64
	if err = tx.QueryRowContext(ctx, `SELECT id FROM audit_head WHERE singleton=1`).Scan(&head); err != nil {
		return nil, databaseError(err)
	}
	st := &c.state
	if st.head == 0 || head < st.head || head-st.head > evidenceAuditGap {
		*st = evidenceState{}
		err = st.load(ctx, tx, func() (*sql.Tx, func()) { return s.besideEvidence(ctx, head) }, wanted)
		st.since = head
	} else {
		err = st.advance(ctx, tx, head)
		if missing := slices.DeleteFunc(wanted, func(repo string) bool { return st.loaded[repo] }); err == nil && len(missing) > 0 {
			err = st.load(ctx, tx, nil, missing)
		}
	}
	if err != nil {
		return nil, err
	}
	st.head = head
	return st.projection(), nil
}

// besideEvidence opens a second snapshot at the same audit head, so that a
// rebuild reads its promotions while it reads its receipts. Without a free
// connection, or after a write between the two, it reads one after the other.
func (s *Store) besideEvidence(ctx context.Context, head int64) (*sql.Tx, func()) {
	wait, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
	conn, err := s.auditReaders.Conn(wait)
	cancel()
	if err != nil {
		return nil, func() {}
	}
	done := func() { _ = conn.Close() }
	tx, err := conn.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		done()
		return nil, func() {}
	}
	done = func() { _ = tx.Rollback(); _ = conn.Close() }
	var at int64
	if err = tx.QueryRowContext(ctx, `SELECT id FROM audit_head WHERE singleton=1`).Scan(&at); err != nil || at != head {
		done()
		return nil, func() {}
	}
	return tx, done
}

// load adds every passed promotion and delivery receipt of repos. It reads
// the promotions on the snapshot beside gives, if any, while it reads the
// receipts on tx.
func (st *evidenceState) load(ctx context.Context, tx *sql.Tx, beside func() (*sql.Tx, func()), repos []string) error {
	if st.loaded == nil {
		*st = evidenceState{since: st.since, head: st.head, loaded: map[string]bool{}, promotions: map[string]*deliveryPromotion{}, receipts: map[string]deliveryReceipt{}, pending: map[string][]string{}}
	}
	read := func(tx *sql.Tx) error {
		promotions, err := deliveryPromotions(ctx, tx, repos, nil)
		maps.Copy(st.promotions, promotions)
		return err
	}
	apart := make(chan bool, 1)
	var err error
	if beside == nil {
		apart <- false
	} else {
		go func() {
			other, done := beside()
			if other != nil {
				err = read(other)
			}
			done()
			apart <- other != nil
		}()
	}
	receipts := st.read(ctx, tx, repos, nil)
	if !<-apart {
		err = read(tx)
	}
	for _, repo := range repos {
		st.loaded[repo] = true
	}
	return errors.Join(err, receipts)
}

// read replaces the receipts of the publications ids; nil reads all of repos.
func (st *evidenceState) read(ctx context.Context, tx *sql.Tx, repos, ids []string) error {
	receipts, pending, err := deliveryReceipts(ctx, tx, repos, ids)
	if err != nil {
		return err
	}
	for _, id := range ids {
		delete(st.receipts, id)
	}
	maps.Copy(st.receipts, receipts)
	for promotion, ids := range pending {
		for _, id := range ids {
			if !slices.Contains(st.pending[promotion], id) {
				st.pending[promotion] = append(st.pending[promotion], id)
			}
		}
	}
	return nil
}

// advance replaces the promotions and publications written after the state's
// head. Other audited writes cost only their audit rows.
func (st *evidenceState) advance(ctx context.Context, tx *sql.Tx, head int64) error {
	changed := map[string][]string{}
	rows, err := tx.QueryContext(ctx, `SELECT resource_type,resource_id,max(id) FROM audit WHERE id>? AND id<=? AND resource_type IN ('promotion','publication') GROUP BY 1,2`, st.head, head)
	err = deliveryRows(rows, err, func(rows *sql.Rows) error {
		var kind, id string
		var at int64
		if err := rows.Scan(&kind, &id, &at); err != nil {
			return err
		}
		changed[kind] = append(changed[kind], id)
		st.since = max(st.since, at)
		return nil
	})
	if err != nil {
		return err
	}
	repos := slices.Collect(maps.Keys(st.loaded))
	publications := changed["publication"]
	if ids := changed["promotion"]; len(ids) > 0 {
		promotions, err := deliveryPromotions(ctx, tx, repos, ids)
		if err != nil {
			return err
		}
		for _, id := range ids {
			delete(st.promotions, id)
			publications = append(publications, st.pending[id]...)
			delete(st.pending, id)
		}
		maps.Copy(st.promotions, promotions)
	}
	if len(publications) == 0 {
		return nil
	}
	return st.read(ctx, tx, repos, publications)
}
