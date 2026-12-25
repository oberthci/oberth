package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

const issueImportBatchSize = 128

// A connection-private TEMP table keeps staged records out of live issues,
// sequence allocation, audit, leases, caches and notifications. The writer pool
// retains its single connection between batches; losing it safely fails import.
// Publication rechecks every ID under the live writer, so intervening imports or
// native creates can never turn an all-new set into a partial replay.
// The caller owns cleanup of the returned table name even when staging fails.
func (s *Store) stageImportedIssues(ctx context.Context, q stateport.IssueImport, source model.IssueImportSource) (string, error) {
	// The identifier is generated locally from rand.Text's base32 alphabet.
	stage := "temp.import_" + rand.Text()
	err := s.observe(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `CREATE TEMP TABLE `+stage+` (position INTEGER PRIMARY KEY, id INTEGER UNIQUE, revision INTEGER, upstream TEXT, repo TEXT, state TEXT, value TEXT)`)
		return databaseError(err)
	})
	if err != nil {
		return stage, err
	}
	for start := 0; start < len(q.Records); start += issueImportBatchSize {
		end := min(start+issueImportBatchSize, len(q.Records))
		err = s.stageImportedIssueBatch(ctx, stage, importedIssueBatch{q.Records[start:end], source, start})
		if err != nil {
			return stage, err
		}
	}
	return stage, nil
}

func (s *Store) dropImportStage(ctx context.Context, stage string) error {
	// Retain ownership until the current writer releases the connection, even
	// after the import's deadline or BusyTimeout. TEMP-only autocommit cleanup
	// needs no main-database write lock and must preserve other imports' stages.
	release, err := s.exclusiveSlot(context.WithoutCancel(ctx), true)
	if err != nil {
		return err
	}
	defer release()
	_, err = s.writer.ExecContext(context.WithoutCancel(ctx), `DROP TABLE IF EXISTS `+stage)
	return databaseError(err)
}

type importedIssueLookup struct {
	issue model.Issue
	err   error
}

func stagedImportIssues(ctx context.Context, tx *sql.Tx, stage string) (map[int64]importedIssueLookup, error) {
	rows, err := tx.QueryContext(ctx, `SELECT i.id,i.value,l.value,coalesce(l.released,0),`+issueMembershipJSON+` FROM `+stage+` s CROSS JOIN issues i ON i.id=s.id LEFT JOIN issue_leases l ON l.issue_id=i.id`)
	if err != nil {
		return nil, databaseError(err)
	}
	existing := make(map[int64]importedIssueLookup)
	err = deliveryRows(rows, nil, func(rows *sql.Rows) error {
		var id int64
		var raw, memberships string
		var lease sql.NullString
		var released bool
		if err := rows.Scan(&id, &raw, &lease, &released, &memberships); err != nil {
			return err
		}
		var issue model.Issue
		decodeErr := json.Unmarshal([]byte(raw), &issue)
		if decodeErr != nil {
			decodeErr = undecodable(issueRecord, decodeErr)
		} else {
			decodeErr = decodeMemberships(memberships, &issue)
			if decodeErr == nil {
				decodeErr = decodeIssueLease(&issue, lease, released)
			}
		}
		existing[id] = importedIssueLookup{issue, decodeErr}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return existing, nil
}

type importedIssueBatch struct {
	records []model.IssueImportRecord
	source  model.IssueImportSource
	start   int
}

func (s *Store) stageImportedIssueBatch(ctx context.Context, stage string, batch importedIssueBatch) error {
	values := make([]string, len(batch.records))
	for i, v := range batch.records {
		issue := v.Issue(batch.source)
		if err := model.CheckIssueBudget(issue); err != nil {
			return stateport.ImportContext(err, stateport.IssueImportFirstLine+batch.start+i, v.ID)
		}
		values[i] = encodeStoredIssue(issue.Content())
	}
	return s.observe(ctx, func(tx *sql.Tx) error {
		for i, v := range batch.records {
			if _, err := tx.ExecContext(ctx, `INSERT INTO `+stage+` VALUES(?,?,?,?,?,?,?)`, batch.start+i, v.ID, 1, v.Upstream, v.Repo, v.State, values[i]); err != nil {
				return stateport.ImportContext(databaseError(err), stateport.IssueImportFirstLine+batch.start+i, v.ID)
			}
		}
		return nil
	})
}

func (s *Store) insertStagedIssues(ctx context.Context, tx *sql.Tx, stage string, q stateport.IssueImport) error {
	if _, err := tx.ExecContext(ctx, `SAVEPOINT import_publish`); err != nil {
		return databaseError(err)
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO issues(id,revision,upstream,repo,state,value,priority) SELECT id,revision,upstream,repo,state,value,json_extract(value,'$.priority') FROM `+stage+` ORDER BY position`)
	if err != nil {
		// Reproduce a failed statement record by record only to retain its original
		// line/ID diagnostic. The enclosing transaction always rolls these writes back.
		if _, rollbackErr := tx.ExecContext(ctx, `ROLLBACK TO import_publish`); rollbackErr == nil {
			return s.importInsertFailure(ctx, tx, q, err)
		}
		return databaseError(err)
	}
	_, err = tx.ExecContext(ctx, `RELEASE import_publish`)
	return databaseError(err)
}

func (s *Store) importInsertFailure(ctx context.Context, tx *sql.Tx, q stateport.IssueImport, cause error) error {
	source, err := q.Source()
	if err != nil {
		return err
	}
	for i, v := range q.Records {
		issue := v.Issue(source)
		if err := s.saveIssue(ctx, tx, &issue, true); err != nil {
			return stateport.ImportContext(err, q.Line(i), v.ID)
		}
	}
	return databaseError(cause)
}
