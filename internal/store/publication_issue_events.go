package store

import (
	"context"
	"database/sql"
	"strconv"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func (s *Store) observePublicationDelivery(ctx context.Context, tx *sql.Tx, p model.Publication, projectCI bool) error {
	if projectCI {
		if err := s.projectPublished(ctx, tx, p); err != nil {
			return err
		}
	}
	return s.landedIssueEvents(ctx, tx, p)
}

func (s *Store) landedIssueEvents(ctx context.Context, tx *sql.Tx, publication model.Publication) error {
	if publication.PromotionID == "" {
		return nil
	}
	p, err := readPromotion(ctx, tx, publication.PromotionID)
	if err != nil {
		return err
	}
	if !model.PublicationLandsPromotion(p, publication) {
		return nil
	}
	rows, err := tx.QueryContext(ctx, `SELECT id,upstream FROM issues WHERE repo=? AND state='open'
 AND CASE WHEN json_valid(value) THEN
 (id IN (SELECT value FROM json_each(?) UNION SELECT value FROM json_each(?))
 OR json_extract(value,'$.branch')=nullif(?,'')) END ORDER BY id`,
		p.Repo, encode(p.MentionedIssueIDs), encode(p.IssueIDs), p.SourceRef)
	var events []stateport.EventWrite
	err = deliveryRows(rows, err, func(rows *sql.Rows) error {
		event := model.AgentEvent{Kind: string(model.EventIssueUpdated), At: publication.UpdatedAt,
			Repo: p.Repo, RunID: publication.RunID, PromotionID: p.ID, Ref: publication.Ref, Summary: "Issue merged"}
		if err := rows.Scan(&event.IssueID, &event.Upstream); err != nil {
			return err
		}
		key := "issue-merged:" + publication.ID + ":" + strconv.FormatInt(event.IssueID, 10)
		events = append(events, stateport.EventWrite{Event: event, Dedupe: key})
		return nil
	})
	if err != nil {
		return err
	}
	return s.writeEvents(ctx, tx, events)
}
