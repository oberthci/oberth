package store

import (
	"cmp"
	"context"
	"encoding/json"
	"slices"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

// AssistBanner reads a bounded audit suffix plus the recorded failure for the cycle.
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
		if err = rows.Scan(&a.ID, &raw, &a.Actor); err != nil {
			return c, "", databaseError(err)
		}
		if err = json.Unmarshal([]byte(raw), &a); err != nil {
			return c, "", undecodable(auditRecord, err)
		}
		audits = append(audits, a)
	}
	if err = rows.Err(); err != nil {
		return c, "", databaseError(err)
	}
	slices.SortFunc(audits, func(a, b stateport.HoldAudit) int { return cmp.Compare(a.ID, b.ID) })
	audits = slices.CompactFunc(audits, func(a, b stateport.HoldAudit) bool { return a.ID == b.ID })
	return c, stateport.AssistBanner(c, audits, q.Cycle.FixSHA), nil
}

const assistBannerIdentitySQL = `SELECT id,details,actor FROM audit WHERE resource_type='run' AND resource_id=?1
 AND action='run.assist' AND coalesce(json_extract(details,'$.Kind'),'')!='offer' AND json_extract(details,'$.NodeID')=?2 AND json_extract(details,'$.PodUID')=?3
 AND json_extract(details,'$.Cycle.Generation')=?4 AND json_extract(details,'$.Cycle.NativeUID')=?5`

const assistBannerSQL = `SELECT id,details,actor FROM (` + assistBannerIdentitySQL + ` ORDER BY id DESC LIMIT ?6)
 UNION ALL SELECT id,details,actor FROM (` + assistBannerIdentitySQL + `
 AND json_extract(details,'$.Cycle.Operation')='resume' AND json_extract(details,'$.FailedExit') IS NOT NULL
 ORDER BY id DESC LIMIT 1)`
