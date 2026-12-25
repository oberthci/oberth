package store

import (
	"context"
	"database/sql"

	"github.com/oberthci/oberth/internal/model"
)

// IssueExport streams one verified snapshot. The caller stages output until
// Inspect returns successfully, including the archive manifest comparison.
type IssueExport struct {
	Upstream string
	Write    func(model.IssueImportRecord) error
}

// Order roots before child milestones and both before ordinary issues. This
// makes each file independently importable after the preceding files. Within
// each group use descending IDs. Sort only keys, never all issue bodies.
const exportOrder = ` ORDER BY CASE WHEN json_extract(i.value,'$.kind')<>'milestone' THEN 2
 WHEN EXISTS(SELECT 1 FROM issue_milestones WHERE issue_id=i.id) THEN 1 ELSE 0 END, i.id DESC`

// A scoped export includes only the global ancestors needed by its members.
const scopedIssueExport = `WITH RECURSIVE chosen(id) AS (
 SELECT id FROM issues WHERE upstream=?
 UNION SELECT m.milestone_id FROM issue_milestones m JOIN chosen c ON m.issue_id=c.id)
 SELECT i.id FROM issues i JOIN chosen c ON c.id=i.id`

func (e *IssueExport) write(ctx context.Context, db *sql.DB) error {
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return databaseError(err)
	}
	defer func() { _ = tx.Rollback() }()
	query := "SELECT i.id FROM issues i"
	var args []any
	if e.Upstream != "" {
		query = scopedIssueExport
		args = []any{e.Upstream}
	}
	rows, err := tx.QueryContext(ctx, query+exportOrder, args...)
	if err != nil {
		return databaseError(err)
	}
	defer func() { _ = rows.Close() }()
	page := make([]model.Issue, 0, 50)
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return databaseError(err)
		}
		v, err := readIssue(ctx, tx, id)
		if err != nil {
			return err
		}
		page = append(page, v)
		if len(page) == cap(page) {
			if err := e.emit(ctx, tx, page); err != nil {
				return err
			}
			page = page[:0]
		}
	}
	if err := rows.Err(); err != nil {
		return databaseError(err)
	}
	return e.emit(ctx, tx, page)
}

func (e *IssueExport) emit(ctx context.Context, tx *sql.Tx, page []model.Issue) error {
	if err := readPageClosers(ctx, tx, page); err != nil {
		return err
	}
	for _, issue := range page {
		if err := e.Write(issue.ExportRecord()); err != nil {
			return err
		}
	}
	return nil
}
