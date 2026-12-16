package store

import (
	"context"
	"database/sql"
	"errors"
)

// groupWrite runs the body and finalizer on this request's goroutine. Its defer
// resolves ownership for errors, panic and Goexit before unwinding the caller.
func (s *Store) groupWrite(ctx context.Context, body func(*sql.Tx) error, after func() error) (err error) {
	m, err := s.beginMember(ctx)
	if m == nil {
		return err
	}
	returned := false
	defer func() {
		p := recover()
		defer func() {
			if m.index == 0 {
				m.awaitTurn()
			} else {
				<-m.turn
			}
			m.complete()
		}()
		if !returned {
			err = databaseError(sql.ErrTxDone)
		}
		err = m.settle(err)
		if p != nil {
			panic(p)
		}
		if err == nil && m.keep {
			s.pendingChanges = m.hints
			err = after()
		}
	}()
	err = m.open()
	if err == nil {
		if cause := ctx.Err(); cause != nil {
			err = databaseError(cause)
		} else {
			err = body(m.group.tx)
		}
	}
	returned = true
	return err
}

// Install the terminal-path defer before any member SQL executes.
func (m *groupMember) open() error {
	_, err := m.group.store.progressExec(m.group.control, m.group.tx, `SAVEPOINT oberth_write_member`)
	return databaseError(err)
}

func (m *groupMember) retain(err error) error {
	g, s := m.group, m.group.store
	var same unchanged
	noop := errors.As(err, &same)
	if cause := m.wait.ctx.Err(); (err == nil || noop) && cause != nil {
		err = databaseError(cause)
		noop = false
	}
	if err != nil {
		if _, recovery := s.progressExec(g.control, g.tx, `ROLLBACK TO oberth_write_member`); recovery != nil {
			g.failure = sql.ErrTxDone
		}
	} else {
		m.keep = true
	}
	if _, recovery := s.progressExec(g.control, g.tx, `RELEASE oberth_write_member`); recovery != nil {
		g.failure = sql.ErrTxDone
		if err == nil {
			err = databaseError(recovery)
			m.keep = false
		}
	}
	if m.keep {
		m.issues, m.audit, m.hints = s.issueWrites, s.auditSpan, s.pendingChanges
		g.dirty = true
	}
	s.issueWrites, s.auditSpan, s.pendingChanges = nil, [2]int64{}, nil
	if noop {
		return nil
	}
	return err
}

func (m *groupMember) settle(err error) error {
	g, s := m.group, m.group.store
	m.err = m.retain(err)
	if g.freeze() {
		g.closePhysical()
	} else {
		<-s.writes
	}
	if m.index == 0 {
		m.awaitTurn()
	} else {
		<-m.turn
	}
	return m.outcome()
}

func (m *groupMember) outcome() error {
	if m.err != nil {
		return m.err
	}
	var uncertain commitFailure
	if errors.As(m.group.failure, &uncertain) {
		return commitFailure{databaseError(uncertain.error)}
	}
	return databaseError(m.group.failure)
}

func (m *groupMember) complete() {
	g, s := m.group, m.group.store
	s.pendingChanges = nil
	defer m.wait.finish()
	if m.index+1 < len(g.members) {
		close(g.members[m.index+1].turn)
		return
	}
	// The physical scope includes every member's ordered finalizer and cleanup.
	_ = g.tx.Rollback()
	g.cancel()
	s.metrics.transaction.record(s.options.Clock().Sub(g.started))
	s.writeState.mu.Lock()
	s.writeState.group = nil
	<-s.writes
	close(g.released)
	s.writeState.mu.Unlock()
}
