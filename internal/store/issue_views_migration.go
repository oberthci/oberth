package store

import (
	"context"
	"database/sql"
)

const issueBacklogSchema = `
ALTER TABLE issues RENAME COLUMN priority TO old_priority;
ALTER TABLE issues ADD COLUMN priority TEXT NOT NULL DEFAULT 'medium' CHECK(priority IN ('high','medium','low','backlog'));
UPDATE issues
SET priority=old_priority,
    value=CASE WHEN json_valid(value) THEN json_remove(value,'$.work_status','$.waiting_reason','$.waiting_detail') ELSE value END;
ALTER TABLE issues DROP COLUMN old_priority;
UPDATE events AS e SET value=json_set(e.value,'$.data',json((
 SELECT json_group_array(e.value -> ('$.data[' || d.key || ']'))
 FROM json_each(e.value,'$.data') d
 WHERE coalesce(CASE WHEN d.type='object' THEN json_extract(d.value,'$.kind') END,'')!='work-status')))
 WHERE e.kind='issue.updated' AND json_type(e.value,'$.data')='array'
 AND EXISTS(SELECT 1 FROM json_each(e.value,'$.data') d
 WHERE CASE WHEN d.type='object' THEN json_extract(d.value,'$.kind') END='work-status');
CREATE INDEX issue_event ON events(repo,json_extract(value,'$.issue_id'),id)
 WHERE kind IN ('issue.updated','issue.leased','issue.released');
CREATE INDEX issue_close_audit ON audit(resource_id,id)
 WHERE resource_type='issue' AND action='issue.close';
`

func migrateIssueViews(ctx context.Context, tx *sql.Tx) error {
	if _, err := tx.ExecContext(ctx, issueBacklogSchema+runIssueSchema); err != nil {
		return databaseError(err)
	}
	// Step 34: repository branch delivery lookup, independent of issue views.
	if _, err := tx.ExecContext(ctx, publicationBranchSchema); err != nil {
		return databaseError(err)
	}
	// Step 34: persisted run-list facts, independent of repository delivery.
	_, err := tx.ExecContext(ctx, runPatchFactsSchema)
	return databaseError(err)
}
