package store

import (
	"context"
	"database/sql"

	"github.com/oberthci/oberth/internal/model"
)

func (s *Store) AssistPatchHead(ctx context.Context, id string) (model.AssistCycle, error) {
	return readAssistPatchHead(ctx, s.readers, id)
}

type assistPatchReader interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func readAssistPatchHead(ctx context.Context, q assistPatchReader, id string) (model.AssistCycle, error) {
	// Read only links while selecting the head. Historical file lists are not
	// materialized beyond the bounded cycle page and the one selected checkpoint.
	rows, err := q.QueryContext(ctx, `SELECT seq,before_digest,after_digest,patch_state FROM assist_cycles WHERE run_id=? AND patch_state!='none' ORDER BY seq`, id)
	if err != nil {
		return model.AssistCycle{}, databaseError(err)
	}
	var links []model.AssistCycle
	for rows.Next() {
		var c model.AssistCycle
		if err = rows.Scan(&c.Sequence, &c.BeforeDigest, &c.AfterDigest, &c.Patch.State); err != nil {
			_ = rows.Close()
			return model.AssistCycle{}, databaseError(err)
		}
		c.Patch.Version = c.Sequence
		links = append(links, c)
	}
	err = rows.Err()
	_ = rows.Close()
	if err != nil {
		return model.AssistCycle{}, databaseError(err)
	}
	p := model.CurrentAssistPatch(links)
	if p.Version == 0 {
		return model.AssistCycle{Patch: p}, nil
	}
	c, err := scanAssistCycle(q.QueryRowContext(ctx, `SELECT `+assistCycleColumns+` FROM assist_cycles WHERE run_id=? AND seq=?`, id, p.Version))
	return c, databaseError(err)
}
