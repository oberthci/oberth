package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func (s *Store) closeLinkedReleasedIssue(ctx context.Context, tx *sql.Tx, issue *model.Issue, actor string) error {
	if issue.State != model.IssueOpen || issue.Kind != model.IssueManual || issue.Repo == "" || issue.Branch == "" {
		return nil
	}
	ids, err := releasedIssueIDs(ctx, tx, issue.Repo)
	if err != nil || !slices.Contains(ids, issue.ID) {
		return err
	}
	if err = s.closeReleasedIssue(ctx, tx, *issue, actor); err != nil {
		return err
	}
	*issue, err = readIssue(ctx, tx, issue.ID)
	return err
}

// A delivered receipt or passed promotion can complete release evidence, in
// either arrival order. Close covered issues before committing that evidence.
func (s *Store) closeReleasedIssues(ctx context.Context, tx *sql.Tx, m mutation) error {
	var query string
	switch m.resource {
	case "publication":
		query = `SELECT r.canonical FROM publications p JOIN repositories r ON r.id=p.repo_id WHERE p.id=? AND p.status='delivered' AND EXISTS (SELECT 1 FROM publications d INDEXED BY released_tag WHERE d.repo_id=p.repo_id AND d.status='delivered' AND json_extract(d.value,'$.release') IS NOT NULL)`
	case "promotion":
		query = `SELECT r.canonical FROM promotions p JOIN repositories r ON r.id=p.repo_id WHERE p.id=? AND p.status='passed' AND EXISTS (SELECT 1 FROM publications d INDEXED BY released_tag WHERE d.repo_id=p.repo_id AND d.status='delivered' AND json_extract(d.value,'$.release') IS NOT NULL)`
	default:
		return nil
	}
	var repo string
	if err := tx.QueryRowContext(ctx, query, m.id).Scan(&repo); err != nil {
		if err == sql.ErrNoRows {
			return nil
		}
		return databaseError(err)
	}
	_, err := s.closeRepoReleasedIssues(ctx, tx, repo, m.actor)
	return err
}

func (s *Store) closeRepoReleasedIssues(ctx context.Context, tx *sql.Tx, repo, actor string) (int, error) {
	ids, err := releasedIssueIDs(ctx, tx, repo)
	if err != nil {
		return 0, err
	}
	for i, id := range ids {
		issue, err := readIssue(ctx, tx, id)
		if err != nil {
			return i, err
		}
		if err = s.closeReleasedIssue(ctx, tx, issue, actor); err != nil {
			return i, err
		}
	}
	return len(ids), nil
}

func releasedIssueIDs(ctx context.Context, tx *sql.Tx, repo string) ([]int64, error) {
	rows, err := tx.QueryContext(ctx, `SELECT id FROM issues WHERE repo=? AND state='open' AND CASE WHEN json_valid(value) THEN json_extract(value,'$.kind') END='manual' AND coalesce(CASE WHEN json_valid(value) THEN json_extract(value,'$.branch') END,'')!=''`, repo)
	if err != nil {
		return nil, databaseError(err)
	}
	ids := []int64{}
	err = deliveryRows(rows, nil, func(rows *sql.Rows) error {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return err
		}
		ids = append(ids, id)
		return nil
	})
	if err != nil || len(ids) == 0 {
		return nil, err
	}
	facts, err := readIssueFacts(ctx, tx, ids)
	if err != nil {
		return nil, err
	}
	evidence := evidenceState{}
	if err = evidence.load(ctx, tx, nil, []string{repo}); err != nil {
		return nil, err
	}
	dates := deliveryDates(evidence.promotions, evidence.receipts)

	out := []int64{}
	for _, fact := range facts {
		if fact.floor.Valid && dates[repo][fact.branch].after(fact.floor.Float64, false) == "released" {
			out = append(out, fact.id)
		}
	}
	return out, nil
}

func (s *Store) closeReleasedIssue(ctx context.Context, tx *sql.Tx, issue model.Issue, actor string) error {
	previous := issue.Clone()
	now := s.options.Clock().UTC()
	issue.State, issue.ClosedAt, issue.UpdatedAt = model.IssueClosed, &now, now
	issue.Revision++
	released := issue.Release(now)
	if err := s.saveIssue(ctx, tx, &issue, false); err != nil {
		return err
	}
	activity := []model.IssueActivity{{Time: now, Kind: "delivery", Summary: "Released; issue closed", Status: "released", Actor: actor, ReleaseTag: issue.ReleasedIn}}
	data, err := json.Marshal(activity)
	if err != nil {
		return err
	}
	event := stateport.EventWrite{Dedupe: fmt.Sprintf("issue-release:%d:%d", issue.ID, issue.Revision), Event: model.AgentEvent{Kind: string(model.EventIssueUpdated), At: now, IssueID: issue.ID, Repo: issue.Repo, Upstream: issue.Upstream, Summary: "Released; issue closed", Data: data}}
	events := []stateport.EventWrite{event}
	if released {
		lease := stateport.Action{Actor: actor, Events: (stateport.Action{Events: events}).LeaseEvent(issue, model.EventIssueReleased)}
		lease.ObserveIssueChange(previous, issue)
		events = append(events, lease.Events...)
	}
	return s.writeEvents(ctx, tx, events)
}

// Existing release evidence receives the same transactional closure on open.
// A repository without newly covered open issues writes nothing.
func (s *Store) reconcileReleasedIssues(ctx context.Context) error {
	rows, err := s.readers.QueryContext(ctx, `SELECT DISTINCT i.repo FROM issues i JOIN repositories r ON r.canonical=i.repo WHERE i.state='open' AND CASE WHEN json_valid(i.value) THEN json_extract(i.value,'$.kind') END='manual' AND coalesce(CASE WHEN json_valid(i.value) THEN json_extract(i.value,'$.branch') END,'')!='' AND EXISTS (SELECT 1 FROM publications p WHERE p.repo_id=r.id AND p.status='delivered' AND json_extract(p.value,'$.release') IS NOT NULL)`)
	if err != nil {
		return databaseError(err)
	}
	repos := []string{}
	err = deliveryRows(rows, nil, func(rows *sql.Rows) error {
		var repo string
		if err := rows.Scan(&repo); err != nil {
			return err
		}
		repos = append(repos, repo)
		return nil
	})
	if err != nil {
		return err
	}
	for _, repo := range repos {
		needed, err := s.releasedRepoNeedsClose(ctx, repo)
		if err != nil {
			return err
		}
		if !needed {
			continue
		}
		m := mutation{"system", "issue.release", "repository", repo, nil}
		err = s.change(ctx, m, func(tx *sql.Tx) error {
			n, err := s.closeRepoReleasedIssues(ctx, tx, repo, "system")
			if err == nil && n == 0 {
				return unchanged{}
			}
			return err
		})
		if err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) releasedRepoNeedsClose(ctx context.Context, repo string) (bool, error) {
	tx, err := s.readers.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return false, databaseError(err)
	}
	defer func() { _ = tx.Rollback() }()
	ids, err := releasedIssueIDs(ctx, tx, repo)
	return len(ids) > 0, err
}
