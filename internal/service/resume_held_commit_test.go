package service_test

import (
	"context"
	"encoding/json"
	"errors"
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
			checkFixtureCommit(t, f, tc.reason)
		})
	}
}

func checkFixtureCommit(t *testing.T, f *fixture, refusal string) {
	t.Helper()
	launches := 0
	f.holds.ResumeFunc = func(ctx context.Context, _ stateport.Run, _ model.LiveHold, q service.HoldResumption) error {
		err := dispatchFixtureCommit(ctx, q)
		if err == nil {
			launches++
		}
		return err
	}
	out, err := requestFixtureCommit(t, f)
	if refusal != "" {
		if publicerr.Classify(err).Reason() != refusal || launches != 0 {
			t.Fatal("invalid commit reached dispatch", err, launches)
		}
		return
	}
	if err != nil || out.Run != runID || out.Cycle != 1 || launches != 1 {
		t.Fatal(out, err, launches)
	}
	requireAssistedFix(t, t.Context(), f)
}

func requireAssistedFix(t *testing.T, ctx context.Context, f *fixture) {
	t.Helper()
	r, err := f.store.Run(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Assistance.Cycles) != 1 || r.Assistance.Cycles[0].FixSHA != head || !r.Origin.HasAssistance() || *r.CommitSHA == head {
		t.Fatal("dispatch changed run identity or lost assistance", r)
	}
}

func TestLiveCommitRechecksPushAndHeadAfterStaging(t *testing.T) {
	for _, tc := range []string{"push denied", "revoked while staging", "moved while staging"} {
		t.Run(tc, func(t *testing.T) { checkStaleCommitAuthority(t, tc) })
	}
}

func checkStaleCommitAuthority(t *testing.T, change string) {
	t.Helper()
	f, r, current := liveCommitFixture(t, true)
	parkFixtureCommit(t, f, r)
	denial := publicerr.New(publicerr.Forbidden, "Push is denied.", "Ask the repository administrator.", nil)
	want := "Push is denied."
	switch change {
	case "push denied":
		f.store.PolicyError = denial
	case "moved while staging":
		want = "fix must be the new branch head"
	}
	f.holds.ResumeFunc = func(ctx context.Context, _ stateport.Run, _ model.LiveHold, q service.HoldResumption) error {
		switch change {
		case "push denied":
			t.Fatal("denied caller reached native preflight")
		case "revoked while staging":
			f.store.PolicyError = denial
		default:
			*current = strings.Repeat("c", 40)
		}
		err := dispatchFixtureCommit(ctx, q)
		if err == nil {
			t.Fatal("stale authorization permitted dispatch")
		}
		return err
	}
	if _, err := requestFixtureCommit(t, f); publicerr.Classify(err).Reason() != want {
		t.Fatal(err)
	}
	after, err := f.store.Run(t.Context(), r.ID)
	if err != nil || after.Assistance.Patch.Version != 0 {
		t.Fatal("refusal published a patch", after.Assistance, err)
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

func TestLiveCommitInspectionRefusalRecordsNoDispatch(t *testing.T) {
	f, run, _ := liveCommitFixture(t, true)
	parkFixtureCommit(t, f, run)
	failure := publicerr.New(publicerr.Conflict, "source inspection is still running", model.HoldRetryRemedy, nil)
	failure.ID = "hold_git_inspection_active"
	f.holds.ResumeFunc = func(ctx context.Context, _ stateport.Run, _ model.LiveHold, q service.HoldResumption) error {
		if err := dispatchFixtureCommit(ctx, q); err != nil {
			return err
		}
		requireAssistedFix(t, ctx, f)
		return failure
	}
	if _, err := requestFixtureCommit(t, f); !errors.Is(err, failure) {
		t.Fatal(err)
	}
	requireAssistedFix(t, t.Context(), f)
	for _, row := range f.store.native.Audits() {
		var audit stateport.HoldAudit
		if json.Unmarshal([]byte(row.Details), &audit) == nil && audit.Reason == "refused after accept, no dispatch: "+failure.Reason() {
			return
		}
	}
	t.Fatal("recorded fix refusal did not retain the no-dispatch audit")
}
