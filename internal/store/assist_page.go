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
		if err = readAssistSteps(ctx, tx, &r); err != nil {
			return err
		}
		return readLatestAssistCycles(ctx, tx, id, &r.Assistance)
	}()
	return r.Assistance, err
}

// Latest attributed cycles annotate run views independently of the history cursor.
func readLatestAssistCycles(ctx context.Context, tx *sql.Tx, id string, h *model.AssistHistory) error {
	if h.Count == 0 {
		return nil
	}
	rows, err := tx.QueryContext(ctx, `SELECT step,seq,outcome,patch_state,patch_size,native_uid,node_id,pod_uid,hold_generation
 FROM assist_cycles WHERE run_id=? AND seq IN (
 SELECT max(seq) FROM assist_cycles WHERE run_id=? AND actor<>'' GROUP BY step)`, id, id)
	if err != nil {
		return databaseError(err)
	}
	defer func() { _ = rows.Close() }()
	h.LatestCycles = map[string]model.AssistCycle{}
	for rows.Next() {
		c := model.AssistCycle{RunID: id}
		if err = rows.Scan(&c.Step, &c.Sequence, &c.Outcome, &c.Patch.State, &c.Patch.Size, &c.NativeUID, &c.NodeID, &c.PodUID, &c.Generation); err != nil {
			return databaseError(err)
		}
		h.LatestCycles[c.Step] = c
	}
	return databaseError(rows.Err())
}
