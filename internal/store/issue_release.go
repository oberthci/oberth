package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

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
