package service_test

import (
	"context"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/gitport"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"github.com/oberthci/oberth/internal/stateport"
)

type liveCommitAdmission struct {
	service.Starter
}

func (liveCommitAdmission) PrepareHeldCommit(_ context.Context, q service.ResumeRequest) ([]sourcecontract.Binding, error) {
	return []sourcecontract.Binding{{Descriptor: sourcecontract.Descriptor{Kind: sourcecontract.Main}, Revision: sourcecontract.Revision{Repository: q.Run.Repo, Commit: q.Commit}}}, nil
}

func TestLiveCommitRequiresDeliveredDescendant(t *testing.T) {
	for _, tc := range []struct {
		name, reason                       string
		hide, unrelated, wrong, superseded bool
	}{
		{name: "parked descendant"},
		{name: "unrelated exact head", unrelated: true, reason: "fix must descend from the failed commit"},
		{name: "unpublished exact head", hide: true, reason: "fix has no delivered push"},
		{name: "ref moved", wrong: true, reason: "fix must be the new branch head"},
		{name: "newer run", superseded: true, reason: "a newer run superseded this hold"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, r, current := liveCommitFixture(t, !tc.unrelated)
			if !tc.hide {
				parkFixtureCommit(t, f, r)
			}
			if tc.wrong {
				*current = strings.Repeat("c", 40)
			}
			if tc.superseded {
				newer := r
				newer.ID, newer.Sequence = "bbbbbbbb", r.Sequence+1
				f.store.native.SeedRun(newer)
			}
			launches := 0
			f.holds.ResumeFunc = func(ctx context.Context, _ stateport.Run, _ model.LiveHold, q service.HoldResumption) error {
				if err := dispatchFixtureCommit(ctx, q); err != nil {
					return err
				}
				launches++
				return nil
			}
			result, err := requestFixtureCommit(t, f)
			if tc.reason != "" {
				if publicerr.Classify(err).Reason() != tc.reason || launches != 0 {
					t.Fatal("invalid commit reached dispatch", err, launches)
				}
				return
			}
			run, readErr := f.store.Run(t.Context(), r.ID)
			checkFixtureCommit(t, result, err, launches, run, readErr)
		})
	}
}

func checkFixtureCommit(t *testing.T, out apicontract.ResumeResult, err error, launches int, r stateport.Run, readErr error) {
	t.Helper()
	if err != nil || readErr != nil || out.Run != r.ID || out.Cycle != 1 || launches != 1 {
		t.Fatal(out, err, launches, readErr)
	}
	if len(r.Assistance.Cycles) != 1 || r.Assistance.Cycles[0].FixSHA != head || !r.Origin.HasAssistance() || *r.CommitSHA == head {
		t.Fatal("dispatch changed run identity or lost assistance", r)
	}
}

func TestLiveCommitRechecksPushAndHeadAfterStaging(t *testing.T) {
	for _, tc := range []string{"push denied", "revoked while staging", "moved while staging"} {
		t.Run(tc, func(t *testing.T) {
			f, r, current := liveCommitFixture(t, true)
			parkFixtureCommit(t, f, r)
			denial := publicerr.New(publicerr.Forbidden, "Push is denied.", "Ask the repository administrator.", nil)
			if tc == "push denied" {
				f.store.PolicyError = denial
			}
			f.holds.ResumeFunc = func(ctx context.Context, _ stateport.Run, _ model.LiveHold, q service.HoldResumption) error {
				if tc == "push denied" {
					t.Fatal("denied caller reached native preflight")
				}
				if tc == "revoked while staging" {
					f.store.PolicyError = denial
				} else {
					*current = strings.Repeat("c", 40)
				}
				err := dispatchFixtureCommit(ctx, q)
				if err == nil {
					t.Fatal("stale authorization permitted dispatch")
				}
				return err
			}
			_, err := requestFixtureCommit(t, f)
			want := "Push is denied."
			if tc == "moved while staging" {
				want = "fix must be the new branch head"
			}
			if publicerr.Classify(err).Reason() != want {
				t.Fatal(err)
			}
			currentRun, err := f.store.Run(t.Context(), r.ID)
			if err != nil || currentRun.Assistance.Patch.Version != 0 {
				t.Fatal("refusal published a patch", currentRun.Assistance, err)
			}
		})
	}
}

func liveCommitFixture(t *testing.T, descendant bool) (*fixture, stateport.Run, *string) {
	t.Helper()
	f := heldFixture(t)
	r, err := f.store.Run(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	r.CommitSHA, r.ObjectSHA = new(strings.Repeat("b", 40)), strings.Repeat("b", 40)
	f.store.native.SeedRun(r)
	current := head
	f.git.Resolve = func(_ context.Context, _ string, ref string) (gitport.Ref, error) {
		return gitport.Ref{Name: ref, ObjectSHA: current, CommitSHA: current}, nil
	}
	f.c.Git = resumeGit{f.git, descendant}
	f.c.Starter = liveCommitAdmission{f.starter}
	f.restart(t)
	return f, r, &current
}

func parkFixtureCommit(t *testing.T, f *fixture, r stateport.Run) {
	t.Helper()
	a := caller()
	q := model.CIRequest{ReceiveID: "parked", Repo: r.Repo, Ref: r.Ref, PreviousSHA: r.ObjectSHA, ObjectSHA: head, CommitSHA: new(head), Actor: a}
	out, err := f.s.Accept(t.Context(), stateport.BatchAcceptance{ReceiveID: q.ReceiveID, Repository: q.Repo, Actor: a, Received: []model.CIRequest{q}})
	if err != nil || len(out.Runs) != 0 {
		t.Fatal("parked push started a run", out, err)
	}
}

func requestFixtureCommit(t *testing.T, f *fixture) (apicontract.ResumeResult, error) {
	t.Helper()
	h := fixtureHold(runID)
	call, err := f.s.PrepareRunResume(t.Context(), workerCaller(), apicontract.RunResumeArgs{ID: h.RunID, Commit: head, Step: h.Step, PodUID: h.PodUID, HoldGeneration: h.Generation})
	return execute(t.Context(), call, err)
}

func dispatchFixtureCommit(ctx context.Context, q service.HoldResumption) error {
	if _, err := q.BeforeResume(ctx); err != nil {
		return err
	}
	return q.CommitDispatch(ctx, stateport.AssistCycleChange{
		Patch:        &model.AssistPatch{State: "sealed", Digest: strings.Repeat("a", 64)},
		BeforeDigest: strings.Repeat("b", 64), AfterDigest: strings.Repeat("c", 64),
	})
}
