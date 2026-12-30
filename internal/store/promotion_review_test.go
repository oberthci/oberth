package store

import (
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestPromotionReviewUsesExactSourceAndLatestIndependentVerdict(t *testing.T) {
	t.Parallel()
	s := testStore(t)
	r, source := accepted(t, s, "branch")
	a := stateport.Action{Actor: source.Request.Actor.Identity, RequireReview: true}
	p := model.Promotion{ID: "promotion", Actor: a.Actor, Caller: source.Request.Actor, Repo: r.Repo, SourceRunID: r.ID, SourceSHA: *r.CommitSHA, ResultSHA: strings.Repeat("b", 40)}
	record := func(who, sha, verdict string) {
		t.Helper()
		requireOK(t, s.RecordReview(t.Context(), stateport.Action{Actor: who}, stepmodel.Review{Repo: r.Repo, SHA: sha, Reviewer: who, RunID: r.ID, Verdict: verdict, Text: "checked"}))
	}
	record("reader", p.ResultSHA, "ok")
	requireCode(t, s.PreparePromotion(t.Context(), a, p), publicerr.Forbidden)
	record("reader", p.SourceSHA, "ok")
	record("reader", p.SourceSHA, "changes")
	requireCode(t, s.PreparePromotion(t.Context(), a, p), publicerr.Forbidden)
	record("reader", p.SourceSHA, "ok")
	_, _ = accepted(t, s, "next")
	execute(t, s.writer, `UPDATE runs SET origin=json_set(origin,'$.actor','reader') WHERE id='next'`)
	requireCode(t, s.PreparePromotion(t.Context(), a, p), publicerr.Forbidden)
	record("parker", p.SourceSHA, "ok")
	parkFix(t, s, r.Repo, p.SourceSHA)
	requireCode(t, s.PreparePromotion(t.Context(), a, p), publicerr.Forbidden)
	record("other", p.SourceSHA, "ok")
	for range stepmodel.ReviewLimit {
		record("third", p.SourceSHA, "changes")
	}
	requireOK(t, s.PreparePromotion(t.Context(), a, p))
}
