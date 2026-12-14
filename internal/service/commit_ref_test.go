package service_test

import (
	"context"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/gitport"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func promotedRefFixture(t *testing.T) (*fixture, stateport.Run) {
	t.Helper()
	f := setup(t)
	old := f.seed(stepmodel.RunPassed)
	old.Ref = "refs/heads/main"
	old.CommitSHA = new(strings.Repeat("b", 40))
	old.ObjectSHA = *old.CommitSHA
	f.store.native.SeedRun(old)
	current := old
	current.ID = "12345678000000000000000000000002"
	current.Ref = "refs/heads/topic"
	current.CommitSHA, current.ObjectSHA = new(head), head
	current.CreatedAt = at().Add(time.Minute)
	f.store.native.SeedRun(current)
	return f, current
}

func TestCommitRefUsesPromotedCommit(t *testing.T) {
	for _, ref := range []string{"main", "refs/heads/main", "refs/tags/release"} {
		t.Run(ref, func(t *testing.T) {
			f, current := promotedRefFixture(t)
			status, err := f.s.Status(t.Context(), caller(), viewQuery{Repo: repository, Ref: ref})
			if err != nil || status.ID != current.ID || status.CommitSHA == nil || *status.CommitSHA != head {
				t.Fatalf("status=%+v err=%v", status, err)
			}
			for _, q := range []viewQuery{{Repo: repository, Ref: ref}, {Repo: repository, SHA: "refs/heads/main"}} {
				out, err := f.s.Wait(t.Context(), caller(), q, time.Minute)
				if err != nil || out.Run == nil || out.Run.ID != current.ID || *out.Run.CommitSHA != head {
					t.Fatalf("wait=%+v err=%v", out, err)
				}
			}
		})
	}
}

func TestCommitRefAbsenceNamesCommit(t *testing.T) {
	f := setup(t)
	_, err := f.s.Status(t.Context(), caller(), viewQuery{Repo: repository, Ref: "main"})
	p := publicerr.Classify(err)
	if p.Code() != publicerr.NotFound || !strings.Contains(p.Reason(), "No run for commit "+head) {
		t.Fatal(p)
	}
}

func TestCommitRefChecksScopeBeforeMirror(t *testing.T) {
	f := setup(t)
	reads := 0
	f.git.Resolve = func(context.Context, string, string) (gitport.Ref, error) {
		reads++
		return gitport.Ref{}, &gitport.AbsentError{}
	}
	_, err := f.s.Status(t.Context(), caller(), viewQuery{Repo: "private/team/widget", Ref: "main"})
	requireCode(t, err, publicerr.NotFound)
	if reads != 0 {
		t.Fatal("read private mirror")
	}
	_, err = f.s.Status(t.Context(), caller(), viewQuery{Repo: repository, Ref: "missing"})
	requireCode(t, err, publicerr.NotFound)
	if reads != 1 {
		t.Fatal("did not read mirror")
	}
}

func TestCommitRefWaitPinsMirrorBeforeRunArrival(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := setup(t)
		old := f.seed(stepmodel.RunPassed)
		old.Ref, old.ObjectSHA, old.CommitSHA = "refs/heads/main", strings.Repeat("b", 40), new(strings.Repeat("b", 40))
		f.store.native.SeedRun(old)
		call, err := f.s.PrepareWait(t.Context(), caller(), viewQuery{Repo: repository, Ref: "main"}, time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		done := make(chan waitOutcome, 1)
		go func() { out, err := call(t.Context()); done <- waitOutcome{out, err} }()
		synctest.Wait()
		select {
		case out := <-done:
			t.Fatalf("finished before current commit run arrived: %+v", out)
		default:
		}
		// Invented event ordering, with no assertion about a production time gap.
		current := old
		current.ID, current.Ref, current.ObjectSHA, current.CommitSHA = "12345678000000000000000000000002", "refs/heads/topic", head, new(head)
		f.store.native.SeedRun(current)
		f.store.native.SeedEvent(model.AgentEvent{Repo: repository, RunID: current.ID, Kind: "run.updated"})
		synctest.Wait()
		out := <-done
		if out.err != nil || out.result.Run == nil || out.result.Run.ID != current.ID {
			t.Fatalf("wait=%+v", out)
		}
	})
}

func TestCommitRefWaitTimeoutNamesCommit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := setup(t)
		out, err := f.s.Wait(t.Context(), caller(), viewQuery{Repo: repository, Ref: "main"}, time.Second)
		if err != nil || !out.TimedOut || out.Run != nil || out.CommitSHA != head {
			t.Fatalf("out=%+v err=%v", out, err)
		}
	})
}

func TestCommitRefTaskPinsCommitAcrossRegistrationGap(t *testing.T) {
	f, db, _, _ := realNoticeFixture(t)
	sha := strings.Repeat("c", 40)
	f.git.Resolve = func(_ context.Context, _ string, ref string) (gitport.Ref, error) {
		return gitport.Ref{Name: ref, ObjectSHA: sha, CommitSHA: sha}, nil
	}
	v := createObservation(t, f, "commit_wait", apicontract.WaitArgs{Repo: repository, Ref: "main"})
	if got := readObservation(t, f, v.TaskID); got.Status != "working" {
		t.Fatal(got)
	}
	f.restart(t)
	b := batch(t)
	b.ReceiveID, b.Runs[0].Request.ReceiveID = "later-receive", "later-receive"
	b.Runs[0].Request.ObjectSHA, b.Runs[0].Request.CommitSHA = sha, new(sha)
	id := "12345678000000000000000000000003"
	b.Runs[0].Prepared = landedAdmission(t, id, b.Runs[0].Request)
	if _, err := db.AcceptBatch(t.Context(), b); err != nil {
		t.Fatal(err)
	}
	sha = strings.Repeat("d", 40) // A subsequent ref move cannot retarget this observation.
	if err := f.s.Finished(t.Context(), service.FinishedRun{RunID: id, Status: stepmodel.RunPassed}); err != nil {
		t.Fatal(err)
	}
	out := observationPayload[apicontract.WaitResult](t, readObservation(t, f, v.TaskID))
	if out.Run == nil || out.Run.ID != id || *out.Run.CommitSHA != strings.Repeat("c", 40) {
		t.Fatal(out)
	}
	again := observationPayload[apicontract.WaitResult](t, readObservation(t, f, v.TaskID))
	if again.Run == nil || again.Run.ID != id {
		t.Fatal(again)
	}
}

func TestCommitRefTaskTimeoutNamesCommit(t *testing.T) {
	f, _, _, _ := realNoticeFixture(t)
	sha := strings.Repeat("c", 40)
	f.git.Resolve = func(_ context.Context, _ string, ref string) (gitport.Ref, error) {
		return gitport.Ref{Name: ref, ObjectSHA: sha, CommitSHA: sha}, nil
	}
	v := createObservation(t, f, "commit_wait", apicontract.WaitArgs{Repo: repository, Ref: "main", TimeoutS: 1})
	f.offset.Store(int64(2 * time.Second))
	out := observationPayload[apicontract.WaitResult](t, readObservation(t, f, v.TaskID))
	if out.Run != nil || out.CommitSHA != sha || !out.TimedOut {
		t.Fatal(out)
	}
}

func TestCommitRefUsesFullRevisionRunRule(t *testing.T) {
	f, current := promotedRefFixture(t)
	second := current
	second.ID = "12345678000000000000000000000004"
	second.Status, second.CreatedAt = stepmodel.RunFailed, at().Add(2*time.Minute)
	f.store.native.SeedRun(second)
	branch, err := f.s.Status(t.Context(), caller(), viewQuery{Repo: repository, Ref: "main"})
	if err != nil {
		t.Fatal(err)
	}
	exact, err := f.s.Status(t.Context(), caller(), viewQuery{Repo: repository, Ref: head})
	if err != nil || branch.ID != exact.ID || branch.ID != second.ID {
		t.Fatal(branch, exact, err)
	}
	page, err := f.s.RunList(t.Context(), caller(), viewQuery{Repo: repository, Ref: "refs/heads/main"})
	if err != nil || len(page.Runs) != 1 || *page.Runs[0].CommitSHA == head {
		t.Fatal("historical run list changed", page, err)
	}
}
