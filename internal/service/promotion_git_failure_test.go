package service_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/gitport"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestPromotionGitFailureBeforeRecord(t *testing.T) {
	t.Parallel()
	for _, stage := range []string{"policy read", "promotion preparation"} {
		for _, side := range []string{"server", "forge"} {
			t.Run(stage+"/"+side, func(t *testing.T) {
				op := "git"
				if side == "forge" {
					op = "forge"
				}
				checkPromotionGitFailure(t, stage, &gitport.UnavailableError{Op: op, Cause: errors.New("private-native-SENTINEL")})
			})
		}
	}
	for _, denied := range []string{"", "SHA256:fixture"} {
		t.Run("forge command/"+denied, func(t *testing.T) {
			checkPromotionGitFailure(t, "policy read", &gitport.UnavailableError{Op: "forge", Command: "ls-remote", DeniedKey: denied, Cause: errors.New("private-native-SENTINEL\nsecond line")})
		})
	}
	t.Run("superseded policy evidence", func(t *testing.T) {
		checkPromotionGitFailure(t, "policy read", &gitport.UnavailableError{Op: "refresh", Cause: errors.New("private-native-SENTINEL: the forge evidence was superseded")})
	})
}

func checkPromotionGitFailure(t *testing.T, stage string, failure *gitport.UnavailableError) {
	t.Helper()
	f := setup(t)
	f.seed(stepmodel.RunPassed)
	calls := 0
	if stage == "policy read" {
		f.source.File = func(context.Context, string, string) (gitport.Ref, gitport.File, error) {
			calls++
			return gitport.Ref{}, gitport.File{}, failure
		}
	} else {
		f.moving.Prepare = func(context.Context, gitport.PromotionRequest) (gitport.Promotion, error) {
			calls++
			return gitport.Promotion{}, failure
		}
	}
	call, err := preparePromotion(t, f, caller(), head)
	if err == nil {
		_, err = call(t.Context())
	}
	checkPromotionFailureMessage(t, publicerr.Classify(err), stage, failure)
	if calls != 1 || f.timers.Fire() {
		t.Fatal("pre-record failure retried or scheduled work", calls)
	}
	checkPromotionFailureLog(t, f, stage, failure)
	rows, err := f.store.Promotions(t.Context(), stateport.RecordFilter{Repositories: []string{repository}, SourceSHA: head})
	if err != nil || len(rows) != 0 {
		t.Fatal("failed preparation created a promotion", rows, err)
	}
	checkMissingPromotionStatus(t, f)
}

func checkPromotionFailureMessage(t *testing.T, problem *publicerr.Error, stage string, failure *gitport.UnavailableError) {
	t.Helper()
	want := map[string]string{
		"git/policy read":             "Server Git policy read failed; no promotion recorded.",
		"git/promotion preparation":   "Server Git promotion preparation failed; no promotion recorded.",
		"forge/policy read":           "Forge Git policy read failed; no promotion recorded.",
		"forge/promotion preparation": "Forge Git promotion preparation failed; no promotion recorded.",
		"refresh/policy read":         "Server Git refresh failed; no promotion recorded.",
	}[failure.Op+"/"+stage]
	code := publicerr.Unavailable
	if failure.Command != "" {
		want = "Forge Git ls-remote failed; no promotion recorded."
	}
	if failure.DeniedKey != "" {
		want, code = "Forge Git ls-remote denied the key; no promotion recorded.", publicerr.Forbidden
	}
	remedy := map[string]string{
		"git":     "Safe to call promote again; ask the operator to check the server Git cache if it fails again.",
		"forge":   "Safe to call promote again after the operator restores forge access.",
		"refresh": "Safe to call promote again; ask the operator to check the server Git cache if it fails again.",
	}[failure.Op]
	if problem == nil || problem.Code() != code || problem.Reason() != want || problem.Remedy() != remedy {
		t.Fatal("promotion lost actionable pre-record diagnosis", problem)
	}
	for _, part := range []string{repository, head, failure.DeniedKey} {
		if !strings.Contains(problem.Error(), part) {
			t.Fatal("public diagnosis lost context", part, problem)
		}
	}
	if strings.Contains(problem.Error(), "SENTINEL") {
		t.Fatal("public diagnosis leaked native detail", problem)
	}
}

func checkPromotionFailureLog(t *testing.T, f *fixture, stage string, failure *gitport.UnavailableError) {
	t.Helper()
	select {
	case logged := <-f.errors:
		side := map[string]string{"git": "server", "forge": "forge", "refresh": "server"}[failure.Op]
		for _, part := range []string{repository, head, stage, "side=" + side, "before record", failure.Command, "cause="} {
			if !strings.Contains(logged.Error(), part) {
				t.Fatal("log lost failure context", part, logged)
			}
		}
		if strings.ContainsAny(logged.Error(), "\n") || strings.Contains(logged.Error(), "SENTINEL") {
			t.Fatal("failure log copied free-form native text")
		}
	default:
		t.Fatal("pre-record failure was not logged")
	}
	select {
	case extra := <-f.errors:
		t.Fatal("failure logged twice", extra)
	default:
	}
}

func checkMissingPromotionStatus(t *testing.T, f *fixture) {
	t.Helper()
	_, err := f.s.PreparePromoteStatus(t.Context(), apicontract.Caller{Actor: caller()}, apicontract.PromoteStatusArgs{ID: head})
	problem := publicerr.Classify(err)
	if problem == nil || problem.Code() != publicerr.NotFound || problem.Reason() != "No promotion was recorded for this ID." || problem.Remedy() != "If promote failed before recording, it is safe to call promote again for the source commit." {
		t.Fatal("status hid the missing promotion record", problem)
	}
}

func TestMissingPromotionRecordStatus(t *testing.T) {
	t.Parallel()
	f := setup(t)
	_, err := f.s.PreparePromoteStatus(t.Context(), apicontract.Caller{Actor: caller()}, apicontract.PromoteStatusArgs{ID: head})
	problem := publicerr.Classify(err)
	if problem == nil || problem.Code() != publicerr.NotFound || problem.Reason() != "No promotion was recorded for this ID." {
		t.Fatal("status hid the missing promotion record", problem)
	}
	_, err = f.s.PreparePromoteRetry(t.Context(), apicontract.Caller{Actor: caller()}, apicontract.PromoteRetryArgs{ID: head})
	if retry := publicerr.Classify(err); retry == nil || retry.Reason() != problem.Reason() {
		t.Fatal("missing promotion readers disagree", retry)
	}
}

func TestHiddenPromotionIsNotReportedAsUnrecorded(t *testing.T) {
	t.Parallel()
	f := setup(t)
	f.seed(stepmodel.RunPassed)
	out := promote(t, f)
	a := caller()
	a.Scope = []string{"other"}
	f.store.Actors[a.Fingerprint] = a
	_, err := f.s.PreparePromoteStatus(t.Context(), apicontract.Caller{Actor: a}, apicontract.PromoteStatusArgs{ID: out.ID})
	problem := publicerr.Classify(err)
	if problem == nil || problem.Code() != publicerr.NotFound || problem.Reason() == "No promotion was recorded for this ID." {
		t.Fatal("repository authorization was relabelled as a missing record", problem)
	}
}

func TestPromotionRetryGitFailureKeepsExistingPromotion(t *testing.T) {
	for _, stage := range []string{"policy read", "promotion preparation"} {
		for _, side := range []string{"forge", "git"} {
			t.Run(stage+"/"+side, func(t *testing.T) { checkRetryGitFailure(t, stage, side) })
		}
	}
}

func checkRetryGitFailure(t *testing.T, stage, side string) {
	t.Helper()
	f := setup(t)
	f.seed(stepmodel.RunPassed)
	p := model.Promotion{ID: "failed", Repo: repository, SourceSHA: head, ResultSHA: head, Caller: caller(), Actor: caller().Identity}
	action := stateport.Action{Actor: p.Actor}
	if err := f.store.PreparePromotion(t.Context(), action, p); err != nil {
		t.Fatal(err)
	}
	if err := f.store.FinishPromotion(t.Context(), action, stateport.PromotionUpdate{ID: p.ID, Revision: 1, Status: model.PromotionFailed}); err != nil {
		t.Fatal(err)
	}
	failPromotionGit(f, stage, &gitport.UnavailableError{Op: side, Command: "ls-remote", Cause: errors.New("connection refused")})
	call, err := f.s.PreparePromoteRetry(t.Context(), apicontract.Caller{Actor: caller()}, apicontract.PromoteRetryArgs{ID: p.ID})
	if err == nil {
		_, err = call(t.Context())
	}
	problem := publicerr.Classify(err)
	want := map[string]string{"forge": "Forge Git ls-remote failed; promotion unchanged.", "git": "Server Git ls-remote failed; promotion unchanged."}[side]
	remedy := map[string]string{"forge": "Call promote retry for this ID after the operator restores forge access.", "git": "Call promote retry for this ID; ask the operator to check the server Git cache if it fails again."}[side]
	if problem == nil || problem.Reason() != want || problem.Remedy() != remedy || !strings.Contains(problem.Error(), "Existing promotion: "+p.ID) {
		t.Fatalf("retry lost existing promotion: %v", problem)
	}
	existing, err := f.store.Promotion(t.Context(), p.ID)
	if err != nil || existing.Status != model.PromotionFailed || existing.Revision != 2 || hasRetest(t, f, p.ID) {
		t.Fatal("failed retry changed predecessor or created successor", existing, err)
	}
}

func failPromotionGit(f *fixture, stage string, failure *gitport.UnavailableError) {
	if stage == "policy read" {
		f.source.File = func(context.Context, string, string) (gitport.Ref, gitport.File, error) {
			return gitport.Ref{}, gitport.File{}, failure
		}
	} else {
		f.moving.Prepare = func(context.Context, gitport.PromotionRequest) (gitport.Promotion, error) {
			return gitport.Promotion{}, failure
		}
	}
}

func TestPromotionLocalWaitDoesNotBlameForge(t *testing.T) {
	for _, tc := range []struct {
		cause error
		want  string
	}{
		{context.Canceled, "Git policy read cancelled; no promotion recorded."},
		{context.DeadlineExceeded, "Git policy read wait ended; no promotion recorded."},
	} {
		t.Run(tc.cause.Error(), func(t *testing.T) {
			f := setup(t)
			failPromotionGit(f, "policy read", &gitport.UnavailableError{Op: "forge", Cause: tc.cause})
			_, err := preparePromotion(t, f, caller(), head)
			problem := publicerr.Classify(err)
			if problem == nil || problem.Reason() != tc.want || problem.Remedy() != "Safe to call promote again; the server Git work may still be running." {
				t.Fatalf("local wait blamed forge: %v", problem)
			}
		})
	}
}

func TestPromotionNativeDeadlineStillNamesForge(t *testing.T) {
	f := setup(t)
	failPromotionGit(f, "policy read", &gitport.UnavailableError{Op: "forge", Command: "ls-remote", Cause: context.DeadlineExceeded})
	_, err := preparePromotion(t, f, caller(), head)
	if problem := publicerr.Classify(err); problem == nil || problem.Reason() != "Forge Git ls-remote failed; no promotion recorded." {
		t.Fatal("native deadline lost forge diagnosis", problem)
	}
}
