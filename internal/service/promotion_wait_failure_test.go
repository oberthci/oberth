package service_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/gitport"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

// A repository lock or gate wait ends with the bare context error. It gets the
// local-wait wording and the promote log line at either stage, for a first
// promote and a retry, and no claim that Git work still runs.
func TestPromotionLockWaitUsesLocalWaitWording(t *testing.T) {
	for _, stage := range []string{"policy read", "promotion preparation"} {
		for _, cause := range []error{context.Canceled, context.DeadlineExceeded} {
			for _, retry := range []bool{false, true} {
				t.Run(fmt.Sprint(stage, "/", cause, "/retry=", retry), func(t *testing.T) {
					checkLockWait(t, stage, cause, retry)
				})
			}
		}
	}
}

func checkLockWait(t *testing.T, stage string, cause error, retry bool) {
	t.Helper()
	f := setup(t)
	f.seed(stepmodel.RunPassed)
	var call apicontract.Call[apicontract.PromoteResult]
	var err error
	record, next := "no promotion recorded.", "Safe to call promote again."
	if retry {
		failedPromotion(t, f, "failed")
		record, next = "promotion unchanged.", "Call promote retry for this ID."
	}
	failPromotionGit(f, stage, fmt.Errorf("repository %s: %w", repository, cause))
	if retry {
		call, err = f.s.PreparePromoteRetry(t.Context(), apicontract.Caller{Actor: caller()}, apicontract.PromoteRetryArgs{ID: "failed"})
	} else {
		call, err = preparePromotion(t, f, caller(), head)
	}
	if err == nil {
		_, err = call(t.Context())
	}
	reason := map[error]string{context.Canceled: " cancelled; ", context.DeadlineExceeded: " wait ended; "}[cause]
	problem := publicerr.Classify(err)
	if problem == nil || problem.Reason() != "Git "+stage+reason+record || problem.Remedy() != next {
		t.Fatalf("lock wait lost the local-wait wording: %v", problem)
	}
	logged := map[error]string{context.Canceled: "operation cancelled", context.DeadlineExceeded: "operation deadline exceeded"}[cause]
	checkOneFailureLog(t, f, `step="`+stage+`"`, `cause="`+logged+`"`, "before record")
}

func failedPromotion(t *testing.T, f *fixture, id string) {
	t.Helper()
	p := model.Promotion{ID: id, Repo: repository, SourceSHA: head, ResultSHA: head, Caller: caller(), Actor: caller().Identity}
	action := stateport.Action{Actor: p.Actor}
	if err := f.store.PreparePromotion(t.Context(), action, p); err != nil {
		t.Fatal(err)
	}
	if err := f.store.FinishPromotion(t.Context(), action, stateport.PromotionUpdate{ID: p.ID, Revision: 1, Status: model.PromotionFailed}); err != nil {
		t.Fatal(err)
	}
}

func checkOneFailureLog(t *testing.T, f *fixture, parts ...string) {
	t.Helper()
	select {
	case logged := <-f.errors:
		for _, part := range parts {
			if !strings.Contains(logged.Error(), part) {
				t.Fatal("failure log lost", part, logged)
			}
		}
	default:
		t.Fatal("failure was not logged")
	}
	select {
	case extra := <-f.errors:
		t.Fatal("failure logged twice", extra)
	default:
	}
}

// A forge copy still updating, or a first clone still running, keeps its own
// public answer: its context cause is not a lock wait.
func TestPromotionUnfinishedTransferKeepsItsAnswer(t *testing.T) {
	for _, unfinished := range []error{&gitport.FetchUnfinishedError{Cause: context.DeadlineExceeded}, &gitport.CloneUnfinishedError{Cause: context.DeadlineExceeded}} {
		f := setup(t)
		f.seed(stepmodel.RunPassed)
		failPromotionGit(f, "policy read", unfinished)
		_, err := preparePromotion(t, f, caller(), head)
		if !errors.Is(err, unfinished) {
			t.Fatalf("unfinished transfer was relabelled: %v", err)
		}
		select {
		case logged := <-f.errors:
			t.Fatal("unfinished transfer was logged as a failure", logged)
		default:
		}
	}
}

// A cache that stops while the promote waits leaves no Git work running, and
// the answer says nothing of work that may still run.
func TestPromotionCacheShutdownDoesNotClaimRunningWork(t *testing.T) {
	f := setup(t)
	f.seed(stepmodel.RunPassed)
	failPromotionGit(f, "promotion preparation", &gitport.UnavailableError{Op: "cache", Cause: context.Canceled})
	call, err := preparePromotion(t, f, caller(), head)
	if err == nil {
		_, err = call(t.Context())
	}
	problem := publicerr.Classify(err)
	if problem == nil || problem.Reason() != "Git promotion preparation cancelled; no promotion recorded." || problem.Remedy() != "Safe to call promote again." {
		t.Fatalf("shutdown cancel claimed running Git work: %v", problem)
	}
	checkOneFailureLog(t, f, `cache_operation="cache"`, `cause="operation cancelled"`)
}

// A failure whose line the shared work's starter already wrote is answered in
// full and logged by nobody else.
func TestPromotionJoinedFailureIsNotLoggedAgain(t *testing.T) {
	f := setup(t)
	f.seed(stepmodel.RunPassed)
	shared := &gitport.UnavailableError{Op: "forge", Command: "fetch", Cause: errors.New("connection refused")}
	if !shared.ClaimLog() {
		t.Fatal("fresh failure was already claimed")
	}
	failPromotionGit(f, "policy read", shared)
	_, err := preparePromotion(t, f, caller(), head)
	if problem := publicerr.Classify(err); problem == nil || problem.Reason() != "Forge Git fetch failed; no promotion recorded." {
		t.Fatal("joined failure lost its answer", problem)
	}
	select {
	case extra := <-f.errors:
		t.Fatal("joined caller logged the starter's failure again", extra)
	default:
	}
}

// The policy read precedes the SHA check: a failure there names the source
// commit only when it is a checked ID, never as an empty line.
func TestPromotionFailureNamesOnlyCheckedSource(t *testing.T) {
	for sha, named := range map[string]bool{"": false, "not-a-commit": false, head: true} {
		t.Run(sha, func(t *testing.T) {
			f := setup(t)
			f.seed(stepmodel.RunPassed)
			failPromotionGit(f, "policy read", &gitport.UnavailableError{Op: "forge", Command: "fetch", Cause: errors.New("connection refused")})
			_, err := preparePromotion(t, f, caller(), sha)
			var problem *publicerr.Error
			if !errors.As(err, &problem) || problem.Reason() != "Forge Git fetch failed; no promotion recorded." {
				t.Fatal("policy read failure lost its answer", err)
			}
			want := []string{"Repository: " + repository, "Step: policy read"}
			if named {
				want = []string{"Repository: " + repository, "Source commit: " + head, "Step: policy read"}
			}
			if !slices.Equal(problem.Context, want) {
				t.Fatalf("source commit line: %q", problem.Context)
			}
			checkOneFailureLog(t, f, "before record")
		})
	}
}

// promote_status as a durable watch (a task) answers an unknown ID as the
// status and retry calls do.
func TestPromotionWatchOfUnknownID(t *testing.T) {
	f, _, _, _ := realNoticeFixture(t)
	raw, err := json.Marshal(apicontract.PromoteStatusArgs{ID: head, TimeoutS: 60})
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.s.CreateTask(t.Context(), workerCaller(), "promote_status", raw)
	problem := publicerr.Classify(err)
	if problem == nil || problem.Code() != publicerr.NotFound || problem.Reason() != "No promotion was recorded for this ID." || problem.Remedy() != "If promote failed before recording, it is safe to call promote again for the source commit." {
		t.Fatal("watch of an unknown promotion lost the missing-record answer", problem)
	}
}
