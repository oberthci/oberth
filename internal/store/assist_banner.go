package store

import (
	"context"
	"encoding/json"
	"slices"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

// AssistBanner reads the exact cycle and a bounded audit suffix for its generation.
func (s *Store) AssistBanner(ctx context.Context, q stateport.HoldAction) (model.AssistCycle, string, error) {
	c, err := s.AssistCycle(ctx, q)
	if err != nil {
		return c, "", err
	}
	rows, err := s.readers.QueryContext(ctx, assistBannerSQL, q.RunID, q.NodeID, q.PodUID, q.Cycle.Generation, q.Cycle.NativeUID, stateport.MaxAssistLogAudits+1)
	if err != nil {
		return c, "", databaseError(err)
	}
	defer rows.Close()
	var audits []stateport.HoldAudit
	for rows.Next() {
		var raw string
		var a stateport.HoldAudit
		if err = rows.Scan(&a.ID, &raw); err != nil {
			return c, "", databaseError(err)
		}
		if err = json.Unmarshal([]byte(raw), &a); err != nil {
			return c, "", refuse(corrupt, err)
		}
		audits = append(audits, a)
	}
	if err = rows.Err(); err != nil {
		return c, "", databaseError(err)
	}
	slices.Reverse(audits)
	return c, stateport.AssistBanner(c, audits), nil
}

const assistBannerSQL = `SELECT id,details FROM audit WHERE resource_type='run' AND resource_id=?
 AND action='run.assist' AND json_extract(details,'$.NodeID')=? AND json_extract(details,'$.PodUID')=?
 AND json_extract(details,'$.Cycle.Generation')=? AND json_extract(details,'$.Cycle.NativeUID')=?
 ORDER BY id DESC LIMIT ?`
