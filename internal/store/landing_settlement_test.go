package store

import (
	"fmt"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestLandingSettlesDespiteNonJSONIssue(t *testing.T) {
	s := testStore(t)
	atomicRepository(t, s)
	issue := manualIssue(t, s)
	branch := fmt.Sprintf("refs/heads/fix/%d-work", issue.ID)
	_, err := s.UpdateIssue(t.Context(), stateport.Action{Actor: "operator"}, model.IssuePatch{ID: issue.ID, Branch: &branch})
	requireOK(t, err)
	promotion, result := prepareClaimLanding(t, s, issue.Repo, branch)
	requireOK(t, s.FinishPromotion(t.Context(), stateport.Action{Actor: "promoter"}, promotion))

	_, err = s.writer.ExecContext(t.Context(), `INSERT INTO issues(id,revision,upstream,repo,state,value) VALUES(999,1,?,?,'open','invalid JSON')`, issue.Upstream, issue.Repo)
	requireOK(t, err)
	requireOK(t, s.SettlePublication(t.Context(), stateport.Action{Actor: "publisher"}, result))
	got, err := s.Publication(t.Context(), result.ID)
	requireOK(t, err)
	if got.Status != model.PublicationDelivered {
		t.Fatalf("publication status = %s", got.Status)
	}
	var events int
	requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT count(*) FROM events WHERE json_extract(value,'$.summary')='Issue merged' AND json_extract(value,'$.issue_id')=?`, issue.ID).Scan(&events))
	if events != 1 {
		t.Fatalf("merge events = %d, want 1", events)
	}
}

func TestUndatedLandingDoesNotEndClaimAtItsStart(t *testing.T) {
	s := testStore(t)
	atomicRepository(t, s)
	now := s.options.Clock()
	s.options.Clock = func() time.Time { return now }
	issue := manualIssue(t, s)
	batch := claimBatch(issue, "claim", "lane")
	acceptClaim(t, s, batch, fmt.Sprintf("#%d claimed for 60m", issue.ID))
	now = now.Add(time.Second)
	promotion, result := prepareClaimLanding(t, s, issue.Repo, batch.Received[0].Ref)
	requireOK(t, s.FinishPromotion(t.Context(), stateport.Action{Actor: "promoter"}, promotion))
	// A retained receipt can lack both the delivery time and its creation fallback.
	_, err := s.writer.ExecContext(t.Context(), `UPDATE publications SET value=json_remove(value,'$.created_at') WHERE id=?`, result.ID)
	requireOK(t, err)
	before := now
	now = time.Time{}
	requireOK(t, s.SettlePublication(t.Context(), stateport.Action{Actor: "publisher"}, result))
	now = before
	got, err := s.ScopedIssue(t.Context(), stateport.IssueScope{}, issue.ID)
	requireOK(t, err)
	if got.Lock == nil || !got.Lock.Merged || got.Lock.Live(now) || got.Lock.EndedAt == nil || !got.Lock.EndedAt.Equal(got.Lock.ExpiresAt) {
		t.Fatalf("undated receipt gave the claim the wrong end: %+v", got.Lock)
	}
}
