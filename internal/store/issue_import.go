package store

import (
	"context"
	"database/sql"
	"errors"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
)

// ImportIssues stages bounded batches privately, then checks and publishes the
// entire ID set in one writer transaction.
// Dry runs and complete replays roll back without audit, events or sequence changes.
func (s *Store) ImportIssues(ctx context.Context, a stateport.Action, q stateport.IssueImport) (_ stateport.IssueImportResult, resultErr error) {
	r := q.Result()
	if !a.AllowsIssueImport() {
		return r, stateport.ImportContext(refuse(forbidden, nil), 1, 0)
	}
	if err := q.Validate(); err != nil {
		return r, err
	}
	source, err := q.Source()
	if err != nil {
		return r, err
	}
	stage, err := s.stageImportedIssues(ctx, q, source)
	defer func() { resultErr = errors.Join(resultErr, s.dropImportStage(ctx, stage)) }()
	if err != nil {
		return r, importOutcome(err)
	}
	details := struct {
		SHA256 string `json:"sha256"`
		Count  int    `json:"count"`
	}{q.FileSHA256, len(q.Records)}
	err = s.change(ctx, mutation{a.Actor, "issue.import", "issue", "", details}, func(tx *sql.Tx) error {
		existing, err := stagedImportIssues(ctx, tx, stage)
		if err != nil {
			return err
		}
		found, err := q.CheckReplay(source, func(id int64) (model.Issue, bool, error) {
			issue, ok := existing[id]
			return issue.issue, ok, issue.err
		})
		if err != nil {
			return err
		}
		r.AlreadyImported = found
		if found {
			return unchanged{}
		}
		if err := s.publishImportedIssues(ctx, tx, stage, q); err != nil {
			return err
		}

		if q.DryRun {
			return unchanged{}
		}
		return nil
	})
	return r, importOutcome(err)
}

func importOutcome(err error) error {
	if err == nil {
		return nil
	}
	var uncertain commitFailure
	if errors.As(err, &uncertain) {
		p := publicerr.Classify(err)
		p.Context = append(p.Context, "Import outcome is uncertain; run the same file again to confirm already imported.")
		return p
	}
	return stateport.ImportContext(err, 1, 0)
}

func (s *Store) publishImportedIssues(ctx context.Context, tx *sql.Tx, stage string, q stateport.IssueImport) error {
	if err := s.insertStagedIssues(ctx, tx, stage, q); err != nil {
		return err
	}
	for _, v := range q.Records {
		s.noteIssueWrite(v.ID)
		s.noteChange(stateport.Change{Repository: v.Repo, Upstream: v.Upstream})
	}
	if q.DryRun {
		return nil
	}
	return nil
}
