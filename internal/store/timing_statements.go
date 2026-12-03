package store

import (
	"context"
	"database/sql"
	"errors"
)

const timingStepsJSON = `(SELECT json_group_object(lower(hex(path)),value) FROM native_timing
WHERE run_id=$run AND kind='step' AND path IN (SELECT CAST(unhex(value) AS TEXT) FROM json_each($paths)))`

const timingPageQuery = `SELECT kind,path,value FROM native_timing WHERE run_id=$run AND kind='workflow' AND path=''
UNION ALL SELECT kind,path,value FROM native_timing WHERE run_id=$run AND kind='step' AND path IN (SELECT CAST(unhex(value) AS TEXT) FROM json_each($paths))`

type timingStatements struct {
	binding, write, detailWrite, page *sql.Stmt
}

type timingTransaction struct {
	*sql.Tx
	queries *timingStatements
	before  string
}

func prepareTimingStatements(ctx context.Context, writer, readers *sql.DB) (*timingStatements, error) {
	s := new(timingStatements)
	for _, entry := range []struct {
		target **sql.Stmt
		query  string
	}{
		{&s.binding, `SELECT r.origin,t.value,
CASE WHEN $keys THEN (SELECT count(*) FROM native_timing WHERE run_id=r.id AND kind='step') ELSE 0 END,
CASE WHEN $dictionary THEN (SELECT coalesce(sum(length(CAST(value AS BLOB))+length(path)),0) FROM native_timing WHERE run_id=r.id AND kind='detail') ELSE 0 END,
CASE WHEN $keys THEN ` + timingStepsJSON + ` ELSE '{}' END,
CASE WHEN $dictionary THEN (SELECT json_group_array(path) FROM native_timing WHERE run_id=r.id AND kind='detail' AND path IN (SELECT value FROM json_each($digests))) ELSE '[]' END,
coalesce((` + expiredNativeTimingSQL + `),0)
FROM runs r LEFT JOIN native_timing t ON t.run_id=r.id AND t.kind='workflow' AND t.path='' WHERE r.id=$run`},
		{&s.write, `INSERT INTO native_timing VALUES(?,?,?,?) ON CONFLICT(run_id,kind,path) DO UPDATE SET value=excluded.value`},
		{&s.detailWrite, `INSERT INTO native_timing VALUES(?,'detail',?,?) ON CONFLICT(run_id,kind,path) DO NOTHING`},
	} {
		stmt, err := writer.PrepareContext(ctx, entry.query)
		if err != nil {
			return nil, errors.Join(databaseError(err), s.close())
		}
		*entry.target = stmt
	}
	var err error
	s.page, err = readers.PrepareContext(ctx, timingPageQuery)
	if err != nil {
		return nil, errors.Join(databaseError(err), s.close())
	}
	return s, nil
}

func (s *timingStatements) close() error {
	var errs []error
	for _, stmt := range []*sql.Stmt{s.binding, s.write, s.detailWrite, s.page} {
		if stmt != nil {
			errs = append(errs, stmt.Close())
		}
	}
	return errors.Join(errs...)
}
