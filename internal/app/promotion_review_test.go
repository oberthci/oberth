package app_test

import (
	"errors"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestPromotionReviewPathsUsePreparedMerge(t *testing.T) {
	t.Parallel()
	// The topic changes feature. Only the default branch changed the policy.
	for _, glob := range []string{"feat*", ".oberth/*"} {
		t.Run(glob, func(t *testing.T) {
			g := promotionGit(t, false)
			g.Git(t, g.Work, "checkout", "main")
			g.Write(t, ".oberth/promotion.yaml", []byte("uplinks_may_promote: true\nrequire_review: 1\nreview_paths: ['"+glob+"']\n"))
			g.CommitFile(t, "protect reviewed paths")
			g.Git(t, g.Work, "push", g.Bare, "main")
			g.Git(t, g.Work, "checkout", "topic")
			f := newMovingFixtureFrom(t, g)
			branch := f.branch(t, stepmodel.RunPassed)
			if glob == "feat*" {
				_, err := f.promote(t)(t.Context())
				var refusal *publicerr.Error
				if !errors.As(err, &refusal) || refusal.Code() != publicerr.Forbidden || f.creates.Load() != 1 {
					t.Fatal("unreviewed merge", err, f.creates.Load())
				}
				who := movingCaller()
				who.Actor.Identity, who.Actor.Fingerprint = "reader", "reader-key"
				record, err := f.svc.PrepareReviewRecord(t.Context(), who, apicontract.ReviewRecordArgs{
					Repo: request().Repository, SHA: g.Commit, RunID: branch.ID, Verdict: "ok", Text: "Checked feature",
				})
				landedOK(t, err)
				_, err = record(t.Context())
				landedOK(t, err)
			}
			out, err := f.promote(t)(t.Context())
			landedOK(t, err)
			if out.CommitSHA == g.Commit || out.TestedRunID != branch.ID {
				t.Fatal(out)
			}
		})
	}
}
