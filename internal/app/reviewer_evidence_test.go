package app_test

import (
	"encoding/json"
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
		})
	}
}

func reviewerRerun(t *testing.T, f *movingFixture, source string, reviewOnly bool) string {
	t.Helper()
	caller := movingCaller()
	caller.Actor.Identity, caller.Actor.Fingerprint = "reader", "reader-key"
	q := apicontract.RunRerunArgs{ID: source}
	if reviewOnly {
		landedOK(t, json.Unmarshal([]byte(`{"review_only":true}`), &q))
	}
	call, err := f.svc.PrepareRunRerun(t.Context(), caller, q)
	landedOK(t, err)
	out, err := call(t.Context())
	landedOK(t, err)
	if out.ID == "" || out.ID == source {
		t.Fatal("expected a fresh reviewer run", out)
	}
	return out.ID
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
		t.Fatal("ordinary reviewer run should block promotion", err)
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
