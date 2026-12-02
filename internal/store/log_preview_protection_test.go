package store

import (
	"context"
	"testing"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestLogPreviewMatchesPromotionAndInspectionBlockers(t *testing.T) {
	for _, kind := range []string{"source", "linked", "inspection"} {
		t.Run(kind, func(t *testing.T) {
			s := testStore(t)
			r, _ := acceptedMode(t, s, "run", kind == "inspection")
			r = previewInspection(t, s, r, kind)
			a := stateport.Action{Actor: "operator"}
			requireOK(t, s.Finish(t.Context(), a, stateport.RunUpdate{ID: r.ID, Revision: r.Revision, Status: stepmodel.RunPassed}))
			want := "inspection protects logs"
			if kind != "inspection" {
				requireOK(t, purgeProtectionCreator(t, s, r, "promotion")())
				if kind == "linked" {
					// Settle the source, then link the tested run to a different
					// pending promotion so the source predicate cannot mask this case.
					requireOK(t, s.FinishPromotion(t.Context(), a, stateport.PromotionUpdate{ID: "promotion", Revision: 1, Status: model.PromotionPassed}))
					p := model.Promotion{ID: "linked", Repo: r.Repo, ResultSHA: r.ObjectSHA, Actor: a.Actor, Caller: actor.Actor{Identity: a.Actor}}
					p.Caller.Identity = a.Actor
					requireOK(t, s.PreparePromotion(t.Context(), a, p))
					requireOK(t, s.FinishPromotion(t.Context(), a, stateport.PromotionUpdate{ID: p.ID, Revision: 1, Status: model.PromotionPending, RunID: r.ID}))
				}
				want = "promotion protects logs"
			}
			head := independentHead(t, s.readers)
			if err := s.BeginPurge(t.Context(), a, r.ID, "preview"); err == nil || publicerr.Classify(err).Code() != publicerr.Conflict {
				t.Fatal("authoritative blocker allowed purge", kind, err)
			}
			reason, err := s.LogProtection(t.Context(), r.ID)
			requireOK(t, err)
			protected, err := s.LogProtectionSnapshot(t.Context())
			requireOK(t, err)
			if !protected[r.ID] || reason != want {
				t.Fatal("authoritative blocker is absent from protection preview", kind, reason, protected)
			}
			requireOK(t, publicerr.CheckMessage(reason, 40))
			var intents int
			requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT count(*) FROM purge`).Scan(&intents))
			if intents != 0 || independentHead(t, s.readers) != head {
				t.Fatal("protection preview mutated intent or audit")
			}
		})
	}
}

func TestLogPreviewUnknownAndUnavailableNeverProtect(t *testing.T) {
	s := testStore(t)
	protected, err := s.LogProtectionSnapshot(t.Context())
	requireOK(t, err)
	if protected["missing"] {
		t.Fatal("missing retained run was classified as protected")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	protected, err = s.LogProtectionSnapshot(ctx)
	if err == nil || len(protected) != 0 {
		t.Fatal("unavailable preview reported affirmative protection", protected, err)
	}
}

func previewInspection(t *testing.T, s *Store, r stateport.Run, kind string) stateport.Run {
	t.Helper()
	if kind != "inspection" {
		return r
	}
	requireOK(t, s.BindWorkflow(t.Context(), stateport.Action{Actor: "operator"}, runBinding(r)))
	var err error
	r, err = s.Run(t.Context(), r.ID)
	requireOK(t, err)
	return cycleWriteForTest(t, s, "operator", cycleIntent(r, "build", 1))
}
