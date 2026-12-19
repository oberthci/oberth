package store

import (
	"context"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

// IssueActivity selects the branch before joining holds, resumes and promotion
// attempts. A hold on an old run still appears when its event is in the window.
// Public summaries contain no audit payload, command, patch or native detail.
func (s *Store) IssueActivity(ctx context.Context, q stateport.IssueActivityQuery) ([]model.IssueActivity, error) {
	if q.All {
		return s.issueAllActivity(ctx, q)
	}
	return s.issueBranchActivity(ctx, q)
}

// activityRecord names the record a branch activity row was read from.
func activityRecord(v model.IssueActivity) storedRecord {
	switch {
	case v.Kind == "push":
		return publicationRecord
	case v.Kind == "hold":
		return eventRecord
	case v.Kind == "promote":
		return promotionRecord
	case v.Kind == "resume" && v.Status == "requested":
		return auditRecord
	}
	return runRecord
}

func (s *Store) issueBranchActivity(ctx context.Context, q stateport.IssueActivityQuery) ([]model.IssueActivity, error) {
	if !q.All && !q.Valid() {
		return nil, refuse(invalid, nil)
	}
	query := `WITH branch AS MATERIALIZED (
 SELECT r.id,r.repo_id,r.status,json_extract(r.summary,'$.created_at') created_at,
 json_extract(r.origin,'$.actor') actor,json_extract(r.origin,'$.resumed_from') resumed_from
 FROM runs r JOIN repositories p ON p.id=r.repo_id WHERE p.canonical=?1 AND r.ref=?2
), attempts AS MATERIALIZED (
 SELECT p.id,p.status,p.value FROM promotions p JOIN branch r ON r.id=json_extract(p.value,'$.source_run_id')
 WHERE p.repo_id=r.repo_id AND json_extract(p.value,'$.source_ref')=?2
), activity(at,kind,summary,status,actor,run,promotion,tie) AS (
 SELECT created_at,'run','Branch run',status,actor,id,'',id FROM branch
 UNION ALL
 SELECT json_extract(p.value,'$.created_at'),'push','Branch publication',p.status,json_extract(p.value,'$.actor'),r.id,'',p.id
 FROM branch r CROSS JOIN publications p ON p.run_id=r.id AND p.repo_id=r.repo_id WHERE json_extract(p.value,'$.ref')=?2
 UNION ALL
 SELECT created_at,'resume','Continued on a fixed commit',status,actor,id,'',id
 FROM branch WHERE coalesce(resumed_from,'')<>''
 UNION ALL
 SELECT e.at,'hold','Waiting for a fix','held','',r.id,'',cast(e.id AS TEXT)
 FROM branch r CROSS JOIN events e INDEXED BY event_run ON json_extract(e.value,'$.run_id')=r.id
 WHERE e.repo=?1 AND e.kind='run.held'
 UNION ALL
 SELECT a.created_at,'resume','Resume requested','requested',a.actor,r.id,'',cast(a.id AS TEXT)
 FROM branch r CROSS JOIN audit a INDEXED BY assist_audit_cycle ON a.resource_id=r.id AND a.resource_type='run' AND a.action='run.assist'
 WHERE json_extract(a.details,'$.Cycle.Operation')='resume'
 UNION ALL
 SELECT json_extract(p.value,'$.requested_at'),'promote','Promotion requested','pending',json_extract(p.value,'$.actor'),json_extract(p.value,'$.source_run_id'),p.id,p.id
 FROM attempts p WHERE json_extract(p.value,'$.requested_at') IS NOT NULL
 UNION ALL
 SELECT json_extract(p.value,'$.finished_at'),'promote','Promotion finished',p.status,json_extract(p.value,'$.actor'),json_extract(p.value,'$.source_run_id'),p.id,p.id
 FROM attempts p WHERE json_extract(p.value,'$.finished_at') IS NOT NULL
), stamped AS (
 SELECT *,substr(rtrim(at,'Z') || CASE WHEN instr(at,'.')=0 THEN '.' ELSE '' END || '000000000',1,29) stamp FROM activity
)
SELECT at,kind,summary,status,coalesce(actor,''),run,promotion FROM stamped
WHERE (?5 OR stamp>=?3) AND stamp<=?4
ORDER BY stamp DESC,kind,run,promotion,tie DESC LIMIT ?6`
	rows, err := s.readers.QueryContext(ctx, query, q.Repo, q.Ref, q.Since.UTC().Format("2006-01-02T15:04:05.000000000"), q.Until.UTC().Format("2006-01-02T15:04:05.000000000"), q.All, model.IssueActivityLimit)
	if err != nil {
		return nil, databaseError(err)
	}
	defer func() { _ = rows.Close() }()
	out := []model.IssueActivity{}
	for rows.Next() {
		var v model.IssueActivity
		var stamp string
		if err := rows.Scan(&stamp, &v.Kind, &v.Summary, &v.Status, &v.Actor, &v.RunID, &v.PromotionID); err != nil {
			return nil, databaseError(err)
		}
		v.Time, err = time.Parse(time.RFC3339Nano, stamp)
		if err != nil {
			return nil, undecodable(activityRecord(v), err)
		}
		out = append(out, v)
	}
	return out, databaseError(rows.Err())
}
