package store

import (
	"context"
	"database/sql"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func (s *Store) AssistHistory(ctx context.Context, id string, after int64, limit int) (model.AssistHistory, error) {
	if after < 0 || limit < 1 || limit > 200 {
		return model.AssistHistory{}, refuse(invalid, nil)
	}
	value, err := s.assistPages.readCommitted(ctx, s, encode(struct {
		ID    string
		After int64
		Limit int
	}{id, after, limit}), func(ctx context.Context) (model.AssistHistory, error) { return s.readAssistPage(ctx, id, after, limit) })
	return value.Clone(), err
}

func (s *Store) readAssistPage(ctx context.Context, id string, after int64, limit int) (model.AssistHistory, error) {
	var r stateport.Run
	r.ID = id
	tx, err := s.readers.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return model.AssistHistory{}, databaseError(err)
	}
	defer func() { _ = tx.Rollback() }()
	err = func() error {
		if err := tx.QueryRowContext(ctx, `SELECT count(nullif(actor,'')),coalesce(max(seq),0) FROM assist_cycles WHERE run_id=?`, id).Scan(&r.Assistance.Count, &r.Assistance.LastSequence); err != nil {
			return databaseError(err)
		}
		cycles, err := tx.QueryContext(ctx, `SELECT `+assistCycleColumns+` FROM assist_cycles WHERE run_id=? AND seq>? ORDER BY seq LIMIT ?`, id, after, limit)
		if err != nil {
			return databaseError(err)
		}
		for cycles.Next() {
			c, e := scanAssistCycle(cycles)
			if e != nil {
				_ = cycles.Close()
				return databaseError(e)
			}
			r.Assistance.Cycles = append(r.Assistance.Cycles, c)
		}
		err = cycles.Err()
		_ = cycles.Close()
		if err != nil {
			return databaseError(err)
		}
		head, err := readAssistPatchHead(ctx, tx, id)
		if err != nil {
			return err
		}
		r.Assistance.Patch = head.Patch
		return readAssistSteps(ctx, tx, &r)
	}()
	return r.Assistance, err
}
