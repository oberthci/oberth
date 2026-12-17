package store

import (
	"context"
	"database/sql"
	"time"

	"github.com/oberthci/oberth/internal/stateport"
)

// A group is one physical transaction scope through ordered finalization.
// Savepoint success is tentative: unacknowledged members share storage failure.
type writeGroup struct {
	store                         *Store
	tx                            *sql.Tx
	control                       context.Context
	cancel                        context.CancelFunc
	started                       time.Time
	cutoff                        uint64
	left                          int
	frozen, closeNeeded, finished bool // writeState.mu; SQL also owns writes
	wake, released                chan struct{}
	members                       []*groupMember // executed calls, in actual slot-acquisition order
	failure                       error
	dirty                         bool
}

type groupMember struct {
	wait   *writeWait
	group  *writeGroup
	turn   chan struct{}
	index  int
	keep   bool
	err    error
	issues []int64
	audit  [2]int64
	hints  map[stateport.Change]struct{}
}

func (s *Store) beginMember(ctx context.Context) (_ *groupMember, err error) {
	r, err := s.registerWrite(ctx, false)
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
	g, err := r.take(true)
	if err != nil {
		s.metrics.slot.record(s.options.Clock().Sub(r.started))
		return nil, err
	}
	if g == nil {
		g, err = s.newWriteGroup(ctx, r)
		if err != nil {
			return nil, err
		}
	}
	r.cancel() // BusyTimeout is acquisition-only; bodies use their caller context.
	m := &groupMember{wait: r, group: g, turn: make(chan struct{}), index: len(g.members)}
	g.members = append(g.members, m)
	r.token = false // the group now owns the token through finalization
	s.issueWrites, s.auditSpan, s.pendingChanges = nil, [2]int64{}, nil
	success = true
	return m, nil
}

func (s *Store) newWriteGroup(ctx context.Context, r *writeWait) (*writeGroup, error) {
	control, cancel := context.WithCancel(context.WithoutCancel(ctx))
	tx, err := s.beginTransaction(ctx, r.wait, context.WithValue(control, groupSQLKey{}, true))
	if err != nil {
		cancel()
		return nil, err
	}
	g := &writeGroup{store: s, tx: tx, control: control, cancel: cancel, started: s.options.Clock(), wake: make(chan struct{}, 1), released: make(chan struct{})}
	s.writeState.mu.Lock()
	s.writeState.group = g
	s.writeState.mu.Unlock()
	return g, nil
}

func (g *writeGroup) requestCloseLocked() {
	g.closeNeeded = true
	select {
	case g.wake <- struct{}{}:
	default:
	}
}

func (g *writeGroup) freeze() bool {
	w := &g.store.writeState
	w.mu.Lock()
	defer w.mu.Unlock()
	if !g.frozen {
		g.frozen = true
		g.cutoff = w.next
		g.left = w.waiting
	}
	return g.closeNeeded || g.left == 0 || w.closing || g.failure != nil
}

// Only the registered first member receives closure requests, including a
// latched wake posted before it parks. It never needs a future writer to arrive.
func (m *groupMember) awaitTurn() {
	g, s := m.group, m.group.store
	for {
		select {
		case <-m.turn:
			return
		case <-g.wake:
			select {
			case s.writes <- struct{}{}:
				s.writeState.mu.Lock()
				current := s.writeState.group == g && !g.finished
				s.writeState.mu.Unlock()
				if current {
					g.closePhysical()
				} else {
					<-s.writes
				}
			case <-m.turn:
				return
			}
		}
	}
}

func (g *writeGroup) drain() {
	defer func() {
		p := recover()
		<-g.released
		if p != nil {
			panic(p)
		}
	}()
	g.closePhysical()
}

func (g *writeGroup) invalidate() {
	c := &g.store.issueFacts
	c.mu.Lock()
	c.facts = nil
	c.generation++
	c.mu.Unlock()
}

func (g *writeGroup) commit() error {
	if g.failure != nil {
		_ = g.tx.Rollback()
		g.invalidate()
		return g.failure
	}
	if !g.dirty {
		err := g.tx.Rollback()
		if err != nil {
			g.invalidate()
		}
		return err
	}
	s := g.store
	s.issueWrites, s.auditSpan = nil, [2]int64{}
	for _, m := range g.members {
		if !m.keep {
			continue
		}
		s.issueWrites = append(s.issueWrites, m.issues...)
		if m.audit[1] != 0 {
			if s.auditSpan[1] == 0 {
				s.auditSpan[0] = m.audit[0]
			}
			s.auditSpan[1] = m.audit[1]
		}
	}
	if err := s.commitWrite(g.control, g.tx); err != nil {
		g.invalidate()
		return commitFailure{err}
	}
	return nil
}

func (g *writeGroup) closePhysical() {
	completed := false
	defer func() {
		if !completed {
			_ = g.tx.Rollback()
			g.invalidate()
			g.failure = sql.ErrTxDone
		}
		g.store.writeState.mu.Lock()
		g.finished = true
		g.store.writeState.mu.Unlock()
		close(g.members[0].turn)
	}()
	g.failure = g.commit()
	completed = true
}
