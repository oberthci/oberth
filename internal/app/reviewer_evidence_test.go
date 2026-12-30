package app_test

import (
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/app"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stepmodel"
	"github.com/oberthci/oberth/internal/workflowpolicy"
)

func TestReviewerRerunBuildEvidence(t *testing.T) {
	t.Run("ordinary", func(t *testing.T) {
		f := newForwardFixture(t)
		first := f.branch(t, stepmodel.RunPassed)
		verifyBuildSelection(t, f, first.ID, true)
		id := reviewerRerun(t, f, first.ID, false)
		verifyBuildSelection(t, f, id, false)
		f.finish(t, id, stepmodel.RunFailed)
		verifyBuildSelection(t, f, id, false)
	})
	for _, status := range []stepmodel.RunStatus{stepmodel.RunFailed, stepmodel.RunCancelled, stepmodel.RunPassed} {
		t.Run("review only "+string(status), func(t *testing.T) {
			f := newForwardFixture(t)
			first := f.branch(t, stepmodel.RunPassed)
			id := reviewerRerun(t, f, first.ID, true)
			verifyBuildSelection(t, f, first.ID, true)
			f.finish(t, id, status)
			verifyBuildSelection(t, f, first.ID, true)
			list, err := f.svc.PrepareRunList(t.Context(), movingCaller(), apicontract.RunListArgs{Limit: 1})
			landedOK(t, err)
			page, err := list(t.Context())
			landedOK(t, err)
			if len(page.Runs) != 1 || page.Runs[0].ID != id {
				t.Fatal("expected the reproduction first", page)
			}
			run := page.Runs[0]
			if !run.ReviewOnly || run.RerunOf != first.ID || run.Status != status {
				t.Fatal("missing reproduction or outcome", run.RunCause, run.Status)
			}
			if status == stepmodel.RunPassed && run.DisplayReason != "review only" {
				t.Fatal("unexplained pass", run.DisplayReason)
			}
			if run.Next != nil && (run.Next.Name == "promote" || run.Next.Name == "run_rerun") {
				t.Fatal("unexpected action on independent reproduction", run.Next)
			}
		})
	}
}

func reviewerRerun(t *testing.T, f *movingFixture, source string, reviewOnly bool) string {
	t.Helper()
	q := apicontract.RunRerunArgs{ID: source, ReviewOnly: reviewOnly}
	call, err := f.svc.PrepareRunRerun(t.Context(), reviewerCaller(), q)
	landedOK(t, err)
	out, err := call(t.Context())
	landedOK(t, err)
	again, err := call(t.Context())
	landedOK(t, err)
	if out.ID == "" || out.ID == source || out.ID != again.ID {
		t.Fatal("expected a fresh reviewer run", out)
	}
	return out.ID
}

func reviewerCaller() apicontract.Caller {
	caller := movingCaller()
	caller.Actor.Identity, caller.Actor.Fingerprint = "reader", "reader-key"
	return caller
}

func TestReviewerRerunRequiresIndependentCleanSource(t *testing.T) {
	f := newForwardFixture(t)
	first := f.branch(t, stepmodel.RunPassed)
	q := apicontract.RunRerunArgs{ID: first.ID, ReviewOnly: true}
	_, err := f.svc.PrepareRunRerun(t.Context(), movingCaller(), q)
	if err == nil || publicerr.Classify(err).Code() != publicerr.InvalidTransition {
		t.Fatal("pusher must not opt out of evidence", err)
	}

	failed := reviewerRerun(t, f, first.ID, false)
	f.finish(t, failed, stepmodel.RunFailed)
	q.ID = failed
	_, err = f.svc.PrepareRunRerun(t.Context(), reviewerCaller(), q)
	if err == nil || publicerr.Classify(err).Code() != publicerr.InvalidTransition {
		t.Fatal("cannot mark a retry of a failed build review-only", err)
	}
	pass := reviewerRerun(t, f, first.ID, true)
	f.finish(t, pass, stepmodel.RunPassed)
	verifyBuildSelection(t, f, failed, false)

	// A normal retry by the original pusher still replaces the failed evidence.
	call, err := f.svc.PrepareRunRerun(t.Context(), movingCaller(), apicontract.RunRerunArgs{ID: failed})
	landedOK(t, err)
	out, err := call(t.Context())
	landedOK(t, err)
	verifyBuildSelection(t, f, out.ID, false)
	f.finish(t, out.ID, stepmodel.RunPassed)
	verifyBuildSelection(t, f, out.ID, true)
}

func TestReviewerRerunAssistedEvidence(t *testing.T) {
	r := releaseRequest()
	build := buildHistory()[0]
	review := build.Clone()
	review.ID, review.Sequence = "review", 2
	review.Origin.RerunOf, review.Origin.Actor = build.ID, "reader"
	review.Origin.Assisted, review.Origin.ReviewOnly = true, true
	h := releaseHistory{review, build}
	rows, err := service.LatestBuild(t.Context(), h, r.Repository, r.Ref.CommitSHA)
	landedOK(t, err)
	if len(rows) != 1 || rows[0].ID != build.ID {
		t.Fatal("assisted reproduction displaced ordinary build", rows)
	}
	_, err = app.VerifiedReleaseFacts(t.Context(), r, workflowpolicy.ReleaseFile, h)
	landedOK(t, err)
	_, err = app.VerifiedReleaseFacts(t.Context(), r, workflowpolicy.ReleaseFile, h[:1])
	expectRefusal(t, err, "release_build")
	h[0].Origin.ReviewOnly = false
	rows, err = service.LatestBuild(t.Context(), h, r.Repository, r.Ref.CommitSHA)
	landedOK(t, err)
	if len(rows) != 1 || rows[0].ID != review.ID {
		t.Fatal("ordinary assisted rerun disappeared", rows)
	}
	_, err = app.VerifiedReleaseFacts(t.Context(), r, workflowpolicy.ReleaseFile, h)
	expectRefusal(t, err, "release_build")
}

// Ask each real gate as well as checking which run supplied its evidence.
func verifyBuildSelection(t *testing.T, f *movingFixture, id string, allow bool) {
	t.Helper()
	r := releaseRequest()
	r.Ref.CommitSHA, r.Ref.ObjectSHA = f.git.Commit, f.git.Commit
	_, err := f.svc.PreparePromote(t.Context(), movingCaller(), apicontract.PromoteArgs{Repo: r.Repository, SHA: f.git.Commit})
	if allow {
		landedOK(t, err)
	} else if err == nil || publicerr.Classify(err).Code() != publicerr.Forbidden {
		t.Fatal("newest ordinary run should block promotion", err)
	}
	facts, err := app.VerifiedReleaseFacts(t.Context(), r, workflowpolicy.ReleaseFile, f.db)
	if !allow {
		expectRefusal(t, err, "release_build")
	} else if err != nil || facts.BuildStatus != "passed" {
		t.Fatal(facts, err)
	}
	rows, err := service.LatestBuild(t.Context(), f.db, r.Repository, f.git.Commit)
	landedOK(t, err)
	if len(rows) != 1 || rows[0].ID != id {
		t.Fatal("wrong promotion evidence, want", id)
	}
	rows, err = service.LatestReleaseBuild(t.Context(), f.db, r.Repository, f.git.Commit)
	landedOK(t, err)
	if len(rows) != 1 || rows[0].ID != id {
		t.Fatal("wrong release evidence, want", id)
	}
}
