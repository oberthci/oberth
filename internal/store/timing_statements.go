package store

import (
	"context"
	"database/sql"
	"errors"
)

type timingStatements struct {
	binding, read, write, detailRead, detailWrite *sql.Stmt
}

type timingTransaction struct {
	*sql.Tx
	queries *timingStatements
}

func prepareTimingStatements(ctx context.Context, db *sql.DB) (*timingStatements, error) {
	s := new(timingStatements)
	for _, entry := range []struct {
		target **sql.Stmt
		query  string
	}{
		{&s.binding, `SELECT r.origin,t.value,
CASE WHEN ? THEN (SELECT count(*) FROM native_timing WHERE run_id=r.id AND kind='step') ELSE 0 END,
CASE WHEN ? THEN (SELECT coalesce(sum(length(CAST(value AS BLOB))+length(path)),0) FROM native_timing WHERE run_id=r.id AND kind='detail') ELSE 0 END
FROM runs r LEFT JOIN native_timing t ON t.run_id=r.id AND t.kind='workflow' AND t.path='' WHERE r.id=?`},
		{&s.read, `SELECT value FROM native_timing WHERE run_id=? AND kind=? AND path=?`},
		{&s.write, `INSERT INTO native_timing VALUES(?,?,?,?) ON CONFLICT(run_id,kind,path) DO UPDATE SET value=excluded.value`},
		{&s.detailRead, `SELECT EXISTS(SELECT 1 FROM native_timing WHERE run_id=? AND kind='detail' AND path=?)`},
		{&s.detailWrite, `INSERT INTO native_timing VALUES(?,'detail',?,?) ON CONFLICT(run_id,kind,path) DO NOTHING`},
	} {
		stmt, err := db.PrepareContext(ctx, entry.query)
		if err != nil {
			return nil, errors.Join(databaseError(err), s.close())
		}
		*entry.target = stmt
	}
	return s, nil
}

func (s *timingStatements) close() error {
	var errs []error
	for _, stmt := range []*sql.Stmt{s.binding, s.read, s.write, s.detailRead, s.detailWrite} {
		if stmt != nil {
			errs = append(errs, stmt.Close())
		}
	}
	return errors.Join(errs...)
}
