package store

import (
	"context"
	"database/sql"
	"errors"
)

type timingStatements struct {
	binding, read, write *sql.Stmt
}

type timingTransaction struct {
	*sql.Tx
	queries *timingStatements
}

func prepareTimingStatements(ctx context.Context, db *sql.DB) (*timingStatements, error) {
	binding, err := db.PrepareContext(ctx, `SELECT origin FROM runs WHERE id=?`)
	if err != nil {
		return nil, databaseError(err)
	}
	read, err := db.PrepareContext(ctx, `SELECT value FROM native_timing WHERE run_id=? AND kind=? AND path=?`)
	if err != nil {
		return nil, errors.Join(databaseError(err), binding.Close())
	}
	write, err := db.PrepareContext(ctx, `INSERT INTO native_timing VALUES(?,?,?,?) ON CONFLICT(run_id,kind,path) DO UPDATE SET value=excluded.value`)
	if err != nil {
		return nil, errors.Join(databaseError(err), read.Close(), binding.Close())
	}
	return &timingStatements{binding: binding, read: read, write: write}, nil
}

func (s *timingStatements) close() error {
	return errors.Join(s.binding.Close(), s.read.Close(), s.write.Close())
}
