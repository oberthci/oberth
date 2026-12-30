package service_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/gitport"
	"github.com/oberthci/oberth/internal/publicerr"
	ports "github.com/oberthci/oberth/internal/service/contracttest"
)

const reviewPolicy = "uplinks_may_promote: true\nrequire_review: 1\n"

func TestPromotionRequiresIndependentReview(t *testing.T) {
	t.Parallel()
	f := legacyPolicyFixture(t, reviewPolicy)
	record := func(who apicontract.Caller, verdict string) error {
		q := apicontract.ReviewRecordArgs{Repo: repository, SHA: head, RunID: runID, Verdict: verdict, Text: "Checked the change"}
		c, err := f.s.PrepareReviewRecord(t.Context(), who, q)
		_, err = execute(t.Context(), c, err)
		return err
	}
	call, err := preparePromotion(t, f, admin(), head)
	_, err = execute(t.Context(), call, err)
	requireCode(t, err, publicerr.Forbidden)
	if !strings.Contains(err.Error(), "ok") {
		t.Fatal(err)
	}
	requireCode(t, record(workerCaller(), "ok"), publicerr.Forbidden)
	call, err = preparePromotion(t, f, caller(), head)
	_, err = execute(t.Context(), call, err)
	requireCode(t, err, publicerr.Forbidden)
	if err := record(adminCaller(), "ok"); err != nil {
		t.Fatal(err)
	}
	call, err = preparePromotion(t, f, caller(), head)
	if err != nil {
		t.Fatal(err)
	}
	if err := record(adminCaller(), "changes"); err != nil {
		t.Fatal(err)
	}
	_, err = call(t.Context())
	requireCode(t, err, publicerr.Forbidden)
	if len(f.store.native.PublicationValues()) != 0 {
		t.Fatal("refusal created a publication")
	}
	if err := record(adminCaller(), "ok"); err != nil {
		t.Fatal(err)
	}
	call, err = preparePromotion(t, f, caller(), head)
	out, err := execute(t.Context(), call, err)
	if err != nil || out.TestedRunID != runID || out.CommitSHA != head || out.Warning != "" {
		t.Fatal(out, err)
	}
}

func TestInvalidReviewPolicyRefusesUplink(t *testing.T) {
	t.Parallel()
	for _, body := range []string{"require_review: 2", "review_paths: [src/*]", "require_review: 1\nreview_paths: ['[']", "require_review: 1\nreview_paths: [../src]"} {
		f := legacyPolicyFixture(t, "uplinks_may_promote: true\n"+body)
		_, err := preparePromotion(t, f, caller(), head)
		requireCode(t, err, publicerr.InvalidInput)
	}
}

func TestPromotionReviewNeedsCompleteDiffForExemption(t *testing.T) {
	t.Parallel()
	f := legacyPolicyFixture(t, reviewPolicy+"review_paths: ['src/*']\n")
	g := f.c.MovingGit.(ports.MovingGitFuncs)
	g.SourceChangesFunc = func(context.Context, gitport.Revision, string, int) (map[string]bool, error) {
		return map[string]bool{"docs/manual": true}, errors.New("truncated diff")
	}
	f.c.MovingGit = g
	f.restart(t)
	call, err := preparePromotion(t, f, caller(), head)
	_, err = execute(t.Context(), call, err)
	requireCode(t, err, publicerr.Forbidden)
}
