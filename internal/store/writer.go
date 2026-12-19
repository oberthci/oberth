package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/oberthci/oberth/internal/stateport"
	"modernc.org/sqlite"
)

// The pinned driver (modernc.org/sqlite v1.54, SQLite 3.53.3) keeps sleeping in
// the busy handler after the context ends; driver v1.61 stops that wait. The
// writer uses busy_timeout(0): immediate lock attempts plus a cancellable wait
// keep both the configured timeout and the deadline on either driver.
func (s *Store) beginWrite(ctx context.Context) (*sql.Tx, func(), error) {
	r, err := s.acquireExclusive(ctx, false)
	if err != nil {
		return nil, nil, err
	}
	complete := false
	defer func() {
		r.cancel()
		if !complete {
			r.releaseToken()
			r.finish()
		}
	}()
	tx, err := s.beginTransaction(ctx, r.wait, ctx)
	if err != nil {
		return nil, nil, err
	}
	s.issueWrites, s.auditSpan, s.pendingChanges = nil, [2]int64{}, nil
	acquired := s.options.Clock()
	complete = true
	return tx, func() {
		_ = tx.Rollback()
		s.metrics.transaction.record(s.options.Clock().Sub(acquired))
		r.releaseToken()
		r.finish()
	}, nil
}

func busy(err error) bool {
	var database *sqlite.Error
	if !errors.As(err, &database) {
		return false
	}
	code := database.Code() & 255
	return code == 5
}

func waitForWriter(ctx context.Context) error {
	// Ten milliseconds bounds lock polling without occupying an SQL connection.
	timer := time.NewTimer(10 * time.Millisecond)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func (s *Store) observe(ctx context.Context, apply func(*sql.Tx) error, events ...stateport.EventWrite) error {
	if err := validateEvents(events); err != nil {
		return err
	}
	err := s.groupWrite(ctx, func(tx *sql.Tx) error {
		if err := apply(tx); err != nil {
			return err
		}
		return s.writeEvents(ctx, tx, events)
	}, func() error { s.publishChanges(); return nil })
	var uncertain commitFailure
	if errors.As(err, &uncertain) {
		return uncertain.error
	}
	return err
}
