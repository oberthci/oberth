package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"slices"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func (s *Store) CreateIssue(ctx context.Context, action stateport.Action, issue model.Issue) (model.Issue, error) {
	action.Events = slices.Clone(action.Events)
	if !action.AllowsIssueUpstream(issue.Upstream) {
		return model.Issue{}, refuse(forbidden, nil)
	}
	if !issue.Kind.Valid() || issue.Title == "" {
		return model.Issue{}, refuse(invalid, nil)
	}
	var err error
	issue, err = issue.NormalizeWorkspace()
	if err != nil {
		return model.Issue{}, err
	}
	issue.Author = action.Actor
	issue.ID = 0
	issue.Revision = 1
	issue.Lock = nil
	issue.LastWorker = nil
	issue.State = model.IssueOpen
	issue.Occurrences = 1
	issue.ClosedAt = nil
	issue.ClosedBy = ""
	issue.CreatedAt = s.options.Clock().UTC()
	issue.UpdatedAt = issue.CreatedAt
	err = s.change(ctx, mutation{action.Actor, "issue.create", "issue", "", issue.Title}, func(tx *sql.Tx) error {
		if err := requireMilestoneAccess(ctx, tx, action, issue.Milestones); err != nil {
			return err
		}
		if err := checkIssueMilestone(ctx, tx, issue); err != nil {
			return err
		}
		if err := s.saveAuthoredIssue(ctx, tx, &issue, true); err != nil {
			return err
		}
		action.ObserveIssue(issue)
		return s.writeEvents(ctx, tx, action.IssueAssignment("", issue))
	}, action.Events...)
	return issue, err
}

func readIssue(ctx context.Context, tx *sql.Tx, id int64) (model.Issue, error) {
	var body, memberships string
	var lease sql.NullString
	var released bool
	if err := tx.QueryRowContext(ctx, `SELECT i.value,l.value,coalesce(l.released,0),`+issueMembershipJSON+` FROM issues i LEFT JOIN issue_leases l ON l.issue_id=i.id WHERE i.id=?`, id).Scan(&body, &lease, &released, &memberships); err != nil {
		return model.Issue{}, databaseError(err)
	}
	var issue model.Issue
	if err := json.Unmarshal([]byte(body), &issue); err != nil {
		return issue, undecodable(issueRecord, err)
	}
	if err := decodeMemberships(memberships, &issue); err != nil {
		return issue, err
	}
	err := decodeIssueLease(&issue, lease, released)
	return issue, err
}

func (s *Store) saveAuthoredIssue(ctx context.Context, tx *sql.Tx, issue *model.Issue, insert bool) error {
	if insert && issue.ID == 0 {
		if err := tx.QueryRowContext(ctx, `SELECT coalesce((SELECT seq+1 FROM sqlite_sequence WHERE name='issues'),1)`).Scan(&issue.ID); err != nil {
			return databaseError(err)
		}
	}
	if err := model.CheckIssueBudget(*issue); err != nil {
		return err
	}
	return s.saveIssue(ctx, tx, issue, insert)
}

func (s *Store) saveIssue(ctx context.Context, tx *sql.Tx, issue *model.Issue, insert bool) error {
	issue.Priority = issue.Priority.Default()
	query := `UPDATE issues SET revision=?,upstream=?,repo=?,state=?,value=?,priority=? WHERE id=?`
	args := []any{issue.Revision, issue.Upstream, issue.Repo, issue.State, encodeStoredIssue(issue.Content()), issue.Priority, issue.ID}
	if insert {
		query = `INSERT INTO issues(revision,upstream,repo,state,value,priority,id) VALUES(?,?,?,?,?,?,?)`
	}
	if _, err := tx.ExecContext(ctx, query, args...); err != nil {
		return databaseError(err)
	}
	if err := saveMemberships(ctx, tx, *issue); err != nil {
		return err
	}
	s.noteIssueWrite(issue.ID)
	s.noteChange(stateport.Change{Repository: issue.Repo, Upstream: issue.Upstream})
	return s.saveIssueLease(ctx, tx, *issue)
}

func (s *Store) Issue(ctx context.Context, id int64) (model.Issue, error) {
	tx, err := s.readers.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return model.Issue{}, databaseError(err)
	}
	defer func() { _ = tx.Rollback() }()
	return readIssue(ctx, tx, id)
}

func (s *Store) UpdateIssue(ctx context.Context, action stateport.Action, patch model.IssuePatch) (model.Issue, error) {
	action.Events = slices.Clone(action.Events)
	if !action.AllowsIssuePatch(patch.Upstream) {
		return model.Issue{}, refuse(forbidden, nil)
	}
	if err := patch.Validate(); err != nil {
		return model.Issue{}, err
	}
	var issue model.Issue
	err := s.change(ctx, mutation{action.Actor, patch.EditAction(), "issue", formatID(patch.ID), map[string]string{"reason": action.Reason}}, func(tx *sql.Tx) error {
		var err error
		issue, err = s.updateIssue(ctx, tx, issueEdit{action, patch})
		return err
	}, action.Events...)
	return issue, err
}

func (s *Store) updateIssue(ctx context.Context, tx *sql.Tx, edit issueEdit) (model.Issue, error) {
	var issue model.Issue
	action, patch := edit.action, edit.patch
	var err error
	issue, err = readIssue(ctx, tx, patch.ID)
	if err != nil {
		return issue, err
	}
	previous := issue.Clone()
	now := s.options.Clock().UTC()
	if err := s.checkIssueEdit(ctx, tx, issue, issueEdit{action, patch}); err != nil {
		return issue, err
	}
	before := encode(issue)
	issue, err = edit.applyWorkspace(ctx, tx, issue)
	if err != nil {
		return issue, err
	}
	if encode(issue) == before {
		return s.saveUnchangedIssue(ctx, tx, issue, edit)
	}
	issue, err = edit.finish(ctx, tx, issue, now)
	if err != nil {
		return issue, err
	}
	if patch.Verification == "confirm" {
		if err := s.releaseIssueLease(ctx, tx, &issue, action); err != nil {
			return issue, err
		}
	}
	action.RenewLease(&issue, now)
	if err := s.renewEditedIssue(ctx, tx, issue, action); err != nil {
		return issue, err
	}
	action.ObserveIssueChange(previous, issue)
	if err := s.writeEvents(ctx, tx, action.IssueAssignment(previous.Owner, issue)); err != nil {
		return issue, err
	}
	return s.saveEditedIssue(ctx, tx, issue, edit)
}

func (edit issueEdit) applyWorkspace(ctx context.Context, tx *sql.Tx, issue model.Issue) (model.Issue, error) {
	patch := edit.patch
	graphChanged := patch.ChangesMilestone(issue)
	if err := requireMilestoneAccess(ctx, tx, edit.action, patch.AddedMilestones()); err != nil {
		return issue, err
	}
	issue, err := patch.ApplyWorkspace(applyIssuePatch(issue, patch))
	if err != nil || !graphChanged {
		return issue, err
	}
	return issue, checkIssueMilestone(ctx, tx, issue)
}

func (s *Store) saveEditedIssue(ctx context.Context, tx *sql.Tx, issue model.Issue, edit issueEdit) (model.Issue, error) {
	if err := s.saveAuthoredIssue(ctx, tx, &issue, false); err != nil {
		return issue, err
	}
	if edit.patch.Repo != nil || edit.patch.Branch != nil {
		if err := s.closeExplicitlyLinkedIssue(ctx, tx, &issue, edit.action); err != nil {
			return issue, err
		}
	}
	return issue, nil
}

func (s *Store) saveUnchangedIssue(ctx context.Context, tx *sql.Tx, issue model.Issue, edit issueEdit) (model.Issue, error) {
	revision := issue.Revision
	if edit.patch.Repo != nil || edit.patch.Branch != nil {
		if err := s.closeExplicitlyLinkedIssue(ctx, tx, &issue, edit.action); err != nil {
			return issue, err
		}
		if issue.Revision != revision {
			return issue, nil
		}
	}
	action := edit.action
	if !action.RenewLease(&issue, s.options.Clock()) {
		return issue, unchanged{}
	}
	if err := s.renewIssueLease(ctx, tx, issue); err != nil {
		return issue, err
	}
	action.LeaseOnly(model.EventIssueLeased)
	action.ObserveIssue(issue)
	return issue, s.saveIssueLease(ctx, tx, issue)
}

// ChangeIssueLock explicitly acquires or renews the session's issue set.
func (s *Store) ChangeIssueLock(ctx context.Context, action stateport.Action, request stateport.IssueLockRequest) error {
	action.Events = slices.Clone(action.Events)
	if err := request.Validate(action); err != nil {
		return err
	}
	details := map[string]any{"request": request, "reason": action.Reason}
	return s.change(ctx, mutation{action.Actor, "issue.lock", "issue", formatID(request.ID), details}, func(tx *sql.Tx) error {
		issue, err := readIssue(ctx, tx, request.ID)
		if err != nil {
			return err
		}
		previous := issue.Clone()
		now := s.options.Clock().UTC()
		work, err := s.issueWork(ctx, tx, issueLeaseScope(issue.ID), now)
		if err != nil {
			return err
		}
		lock := work[issue.ID]
		if err := request.CheckHolder(&lock, now); err != nil {
			return err
		}
		if request.Takeover {
			details["previous"] = issue.Lock
		}
		if request.Release {
			if issue.Lock == nil {
				return unchanged{}
			}
			issue.Release(now)
		} else {
			issue.Lock = request.Lock(&lock, now)
			issue.LastWorker = nil
			if err = s.renewIssueLease(ctx, tx, issue); err != nil {
				return err
			}
		}
		action.ObserveIssueChange(previous, issue)
		return s.saveIssueLease(ctx, tx, issue)
	}, action.Events...)
}

func (s *Store) CloseIssue(ctx context.Context, action stateport.Action, request stateport.IssueClose) error {
	action.Events = slices.Clone(action.Events)
	var details map[string]string
	return s.change(ctx, mutation{action.Actor, "issue.close", "issue", formatID(request.ID), &details}, func(tx *sql.Tx) error {
		issue, err := readIssue(ctx, tx, request.ID)
		if err != nil {
			return err
		}
		if issue.Revision != request.Revision || issue.CIWorkID != request.WorkID {
			return refuse(issueChanged, nil)
		}
		previous := issue.Clone()
		now := s.options.Clock().UTC()
		if err := action.CheckIssueClose(issue); err != nil {
			return err
		}
		if issue.State != model.IssueClosed {
			work, err := s.issueWork(ctx, tx, issueLeaseScope(issue.ID), now)
			if err != nil {
				return err
			}
			lock := work[issue.ID]
			if err := action.CheckWorkHolder(&lock, now); err != nil {
				return err
			}
		}
		if issue.State == model.IssueClosed {
			return unchanged{}
		}
		if err := s.releaseIssueLease(ctx, tx, &issue, action); err != nil {
			return err
		}
		details = action.IssueCloseDetails(issue)
		issue.AwaitingVerification = nil
		issue.State = model.IssueClosed
		issue.ClosedAt = &now
		issue.ClosedBy = action.Actor
		issue.UpdatedAt = now
		issue.Revision++
		action.ObserveIssueChange(previous, issue)
		return s.saveIssue(ctx, tx, &issue, false)
	}, action.Events...)
}

type issueEdit struct {
	action stateport.Action
	patch  model.IssuePatch
}

func (s *Store) checkIssueEdit(ctx context.Context, tx *sql.Tx, issue model.Issue, edit issueEdit) error {
	if !edit.patch.Matches(issue) {
		return refuse(issueChanged, nil)
	}
	if err := edit.action.CheckVerificationOptIn(issue, edit.patch); err != nil {
		return err
	}
	if !edit.action.Caller.PushOnly() {
		return nil
	}
	work, err := s.issueWork(ctx, tx, issueLeaseScope(issue.ID), s.options.Clock())
	if err != nil {
		return err
	}
	lock := work[issue.ID]
	issue.Lock = &lock
	return edit.action.CheckIssueClaim(issue, s.options.Clock())
}
func (s *Store) renewEditedIssue(ctx context.Context, tx *sql.Tx, issue model.Issue, action stateport.Action) error {
	if !action.CanRenewLease(issue.Lock) {
		return nil
	}
	return s.renewIssueLease(ctx, tx, issue)
}

func applyIssuePatch(issue model.Issue, patch model.IssuePatch) model.Issue {
	if patch.Title != nil {
		issue.Title = *patch.Title
	}
	if patch.Body != nil {
		issue.Body = *patch.Body
	}
	if patch.Upstream != nil {
		issue.Upstream = *patch.Upstream
	}
	return issue
}

// ReopenIssue is an explicit versioned manual action; CI projection owns CI state.
func (s *Store) ReopenIssue(ctx context.Context, action stateport.Action, request stateport.IssueClose) error {
	action.Events = slices.Clone(action.Events)
	return s.change(ctx, mutation{action.Actor, "issue.reopen", "issue", formatID(request.ID), nil}, func(tx *sql.Tx) error {
		issue, err := readIssue(ctx, tx, request.ID)
		if err != nil {
			return err
		}
		if issue.Kind == model.IssueCI {
			return refuse(transition, nil)
		}
		if issue.Revision != request.Revision {
			return refuse(issueChanged, nil)
		}
		if issue.State == model.IssueOpen {
			return unchanged{}
		}
		previous := issue.Clone()
		now := s.options.Clock().UTC()
		if err := s.releaseIssueLease(ctx, tx, &issue, action); err != nil {
			return err
		}
		issue.State = model.IssueOpen
		issue.ReopenedAt = &now
		issue.ReleasedIn = ""
		issue.ClosedAt = nil
		issue.ClosedBy = ""
		issue.UpdatedAt = now
		issue.Revision++
		action.ObserveIssueChange(previous, issue)
		return s.saveIssue(ctx, tx, &issue, false)
	}, action.Events...)
}

// DeleteIssue removes only an unreferenced manual record under its current lock and revision.
func (s *Store) DeleteIssue(ctx context.Context, action stateport.Action, request stateport.IssueClose) error {
	action.Events = slices.Clone(action.Events)
	return s.change(ctx, mutation{action.Actor, "issue.delete", "issue", formatID(request.ID), map[string]string{"reason": action.Reason}}, func(tx *sql.Tx) error {
		issue, err := readIssue(ctx, tx, request.ID)
		if err != nil {
			return err
		}
		if err := action.CheckIssueDeletion(issue); err != nil {
			return err
		}
		if issue.Kind == model.IssueCI {
			return refuse(transition, nil)
		}
		if issue.Revision != request.Revision {
			return refuse(issueChanged, nil)
		}
		if issue.State != model.IssueClosed {
			now := s.options.Clock()
			work, err := s.issueWork(ctx, tx, issueLeaseScope(issue.ID), now)
			if err != nil {
				return err
			}
			lock := work[issue.ID]
			if err := action.CheckWorkHolder(&lock, now); err != nil {
				return err
			}
		}
		if err := checkMilestoneDelete(ctx, tx, issue); err != nil {
			return err
		}
		action.ObserveIssue(issue)
		if _, err := tx.ExecContext(ctx, `DELETE FROM issues WHERE id=?`, issue.ID); err != nil {
			return refuse(conflict, err)
		}
		s.noteIssueWrite(issue.ID)
		return nil
	}, action.Events...)
}

func (edit issueEdit) finish(ctx context.Context, tx *sql.Tx, issue model.Issue, now time.Time) (model.Issue, error) {
	var pushed bool
	if fix := issue.AwaitingVerification; fix != nil && edit.patch.Verification == "confirm" {
		var err error
		pushed, err = (commitActor{issue.Repo, fix.SHA, edit.action.Actor}).pushed(ctx, tx, false)
		if err != nil {
			return issue, err
		}
	}
	if err := issue.VerifyRelease(edit.patch.Verification, edit.action.Actor, now, pushed); err != nil {
		return issue, err
	}
	if issue.Title == "" {
		return issue, refuse(invalid, nil)
	}
	issue.Revision++
	issue.UpdatedAt = now
	return issue, nil
}

func (s *Store) releaseIssueLease(ctx context.Context, tx *sql.Tx, issue *model.Issue, action stateport.Action) error {
	if !issue.Release(s.options.Clock().UTC()) {
		return nil
	}
	return s.writeEvents(ctx, tx, action.LeaseEvent(*issue, model.EventIssueReleased))
}
