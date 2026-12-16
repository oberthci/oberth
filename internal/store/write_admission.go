package store

import (
	"context"
	"database/sql"
	"errors"
	"sync"
	"time"
)

// writeState describes ownership, not a second work queue. Waiting callers
// remain blocked on writes; only executed members belong to a writeGroup.
type writeState struct {
	mu      sync.Mutex
	users   int
	drained chan struct{}
	closed  chan struct{}
	closing bool
	next    uint64
	waiting int
	group   *writeGroup
}

type writeWait struct {
	store          *Store
	ctx, wait      context.Context
	cancel         context.CancelFunc
	ticket         uint64
	pending, token bool
	cleanup        bool
	started        time.Time
}

func (s *Store) registerWrite(ctx context.Context, cleanup bool) (*writeWait, error) {
	w := &s.writeState
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closing {
		return nil, databaseError(sql.ErrConnDone)
	}
	if w.closed == nil {
		w.closed = make(chan struct{})
	}
	w.next++
	w.waiting++
	w.users++
	r := &writeWait{store: s, ctx: ctx, ticket: w.next, pending: true, cleanup: cleanup, started: s.options.Clock()}
	if cleanup {
		r.wait, r.cancel = context.WithCancel(ctx)
	} else {
		r.wait, r.cancel = context.WithTimeout(ctx, s.options.BusyTimeout)
	}
	return r, nil
}

func (r *writeWait) unqueueLocked() {
	if !r.pending {
		return
	}
	r.pending = false
	w := &r.store.writeState
	w.waiting--
	if g := w.group; g != nil && g.frozen && r.ticket <= g.cutoff {
		g.left--
		if g.left == 0 {
			g.requestCloseLocked()
		}
	}
}

func (r *writeWait) finish() {
	r.cancel()
	w := &r.store.writeState
	w.mu.Lock()
	r.unqueueLocked()
	w.users--
	if w.closing && w.users == 0 {
		close(w.drained)
	}
	w.mu.Unlock()
}

func (r *writeWait) releaseToken() {
	if r.token {
		<-r.store.writes
		r.token = false
	}
}

func (r *writeWait) acquireToken() error {
	closed := r.store.writeState.closed
	if r.cleanup {
		closed = nil
	} // Admitted TEMP cleanup drains before pools close.
	select {
	case r.store.writes <- struct{}{}:
		r.token = true
		return nil
	case <-r.wait.Done():
		return refuse(locked, r.wait.Err())
	case <-closed:
		return databaseError(sql.ErrConnDone)
	}
}

func (g *writeGroup) accepts(r *writeWait, grouped bool) bool {
	return grouped && g != nil && r.ticket <= g.cutoff && !g.finished
}

func (r *writeWait) inspectOwner(grouped bool) (*writeGroup, bool, error) {
	s, w := r.store, &r.store.writeState
	w.mu.Lock()
	g := w.group
	permitted := (!w.closing || r.cleanup) && r.wait.Err() == nil
	if g != nil && (!permitted || !g.accepts(r, grouped)) {
		w.mu.Unlock()
		r.token = false // The preceding group's final member releases this token.
		g.drain()
		return nil, true, nil
	}
	if !permitted {
		w.mu.Unlock()
		r.releaseToken()
		if err := r.wait.Err(); err != nil {
			return nil, false, refuse(locked, err)
		}
		return nil, false, databaseError(sql.ErrConnDone)
	}
	r.unqueueLocked()
	w.mu.Unlock()
	s.metrics.slot.record(s.options.Clock().Sub(r.started))
	return g, false, nil
}

// take settles an old cohort before a new, canceled or exclusive owner can
// touch its connection. Reacquisition is an ownership handoff, never body replay.
func (r *writeWait) take(grouped bool) (*writeGroup, error) {
	for {
		if err := r.acquireToken(); err != nil {
			return nil, err
		}
		g, again, err := r.inspectOwner(grouped)
		if !again {
			return g, err
		}
	}
}

func (s *Store) acquireExclusive(ctx context.Context, cleanup bool) (_ *writeWait, err error) {
	r, err := s.registerWrite(ctx, cleanup)
	if err != nil {
		return nil, err
	}
	success := false
	defer func() {
		if !success {
			r.releaseToken()
			r.finish()
		}
	}()
	if _, err = r.take(false); err != nil {
		s.metrics.slot.record(s.options.Clock().Sub(r.started))
		return nil, err
	}
	success = true
	return r, nil
}

func (s *Store) exclusiveSlot(ctx context.Context, cleanup bool) (func(), error) {
	r, err := s.acquireExclusive(ctx, cleanup)
	if err != nil {
		return nil, err
	}
	return func() { r.releaseToken(); r.finish() }, nil
}

func (s *Store) beginTransaction(ctx, wait, control context.Context) (*sql.Tx, error) {
	started := s.options.Clock()
	defer func() { s.metrics.lock.record(s.options.Clock().Sub(started)) }()
	for {
		if err := wait.Err(); err != nil {
			return nil, refuse(locked, err)
		}
		tx, err := s.writer.BeginTx(control, nil)
		if err == nil {
			return tx, nil
		}
		if cause := ctx.Err(); cause != nil {
			return nil, refuse(locked, errors.Join(cause, err))
		}
		if !busy(err) {
			return nil, databaseError(err)
		}
		if err = waitForWriter(wait); err != nil {
			return nil, refuse(locked, err)
		}
	}
}

func (s *Store) closeWriteAdmission() <-chan struct{} {
	w := &s.writeState
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.closing {
		w.closing = true
		if w.users != 0 {
			w.drained = make(chan struct{})
		}
		if w.closed == nil {
			w.closed = make(chan struct{})
		}
		close(w.closed)
	}
	if w.group != nil {
		w.group.requestCloseLocked()
	}
	if w.users == 0 {
		return nil
	}
	return w.drained
}
