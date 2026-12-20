package store

import (
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestLiveCommitDispatchSealsFixAndEvidenceExclusion(t *testing.T) {
	s, r := assistFixture(t)
	reserve := cycleIntent(r, "build", 1)
	reserve.Argv, reserve.TimeoutS, reserve.Cycle.Operation = nil, 0, "reserve"
	r = cycleWriteForTest(t, s, "operator", reserve)
	dispatch := checkpointIntent(r, reserve.Cycle.Generation)
	dispatch.Cycle.Operation, dispatch.Cycle.FixSHA = "resume", strings.Repeat("b", 40)
	caller := stateport.Action{Actor: "operator"}
	if err := s.Assist(t.Context(), caller, dispatch); publicerr.Classify(err).Reason() != "fix has no delivered push" {
		t.Fatal("dispatch did not require a current push receipt", err)
	}
	parkAssistFix(t, s, r, dispatch.Cycle.FixSHA)
	r = cycleWriteForTest(t, s, caller.Actor, dispatch)
	if len(r.Assistance.Cycles) != 1 || r.Assistance.Cycles[0].FixSHA != dispatch.Cycle.FixSHA || !r.Origin.Assisted || r.Assistance.Patch.State != "sealed" {
		t.Fatal("dispatch did not atomically record the fix, patch and assisted flag", r.Assistance, r.Origin)
	}
	requireOneCommitDispatch(t, s, r, dispatch)
	update := stateport.RunUpdate{ID: r.ID, Revision: r.Revision, Status: stepmodel.RunPassed, ProjectCI: true}
	if err := s.Finish(t.Context(), caller, update); err == nil {
		t.Fatal("commit-backed repair became build evidence")
	}
	update.ProjectCI = false
	requireOK(t, s.Finish(t.Context(), caller, update))
}

// The recorded dispatch may be sent again. Another fix or patch may not, and
// neither may a run that a person stopped.
func requireOneCommitDispatch(t *testing.T, s *Store, r stateport.Run, dispatch stateport.HoldAction) {
	t.Helper()
	caller := stateport.Action{Actor: "operator"}
	dispatch.Revision = r.Revision
	requireOK(t, s.Assist(t.Context(), caller, dispatch))
	after, err := s.Run(t.Context(), r.ID)
	requireOK(t, err)
	if after.Revision != r.Revision || len(after.Assistance.Cycles) != 1 {
		t.Fatal("a repeated dispatch changed the record", after.Revision, r.Revision)
	}
	other := *dispatch.Cycle
	other.AfterDigest = strings.Repeat("9", 64)
	second := dispatch
	second.Cycle = &other
	if err := s.Assist(t.Context(), caller, second); err == nil {
		t.Fatal("an existing intent allowed a second dispatch")
	}
}

func TestLiveCommitRepeatRefusesStoppedRun(t *testing.T) {
	s, r := assistFixture(t)
	reserve := cycleIntent(r, "build", 1)
	reserve.Argv, reserve.TimeoutS, reserve.Cycle.Operation = nil, 0, "reserve"
	r = cycleWriteForTest(t, s, "operator", reserve)
	dispatch := checkpointIntent(r, reserve.Cycle.Generation)
	dispatch.Cycle.Operation, dispatch.Cycle.FixSHA = "resume", strings.Repeat("b", 40)
	parkAssistFix(t, s, r, dispatch.Cycle.FixSHA)
	r = cycleWriteForTest(t, s, "operator", dispatch)
	caller := stateport.Action{Actor: "operator"}
	_, err := s.Cancel(t.Context(), caller, stateport.RunCancellation{ID: r.ID, Revision: r.Revision})
	requireOK(t, err)
	r, err = s.Run(t.Context(), r.ID)
	requireOK(t, err)
	dispatch.Revision = r.Revision
	if err := s.Assist(t.Context(), caller, dispatch); publicerr.Classify(err).Reason() != "run cannot resume" {
		t.Fatal("a stopped run sent its recorded dispatch again", err)
	}
}

func parkAssistFix(t *testing.T, s *Store, r stateport.Run, sha string) {
	t.Helper()
	_, seed := accepted(t, s, "push-seed")
	q := model.CIRequest{ReceiveID: "parked-assist-fix", Repo: r.Repo, Ref: r.Ref, PreviousSHA: r.ObjectSHA, ObjectSHA: sha, CommitSHA: &sha, Actor: seed.Request.Actor}
	out, err := s.AcceptBatch(t.Context(), stateport.BatchAcceptance{ReceiveID: q.ReceiveID, Repository: q.Repo, Actor: q.Actor, Received: []model.CIRequest{q}})
	requireOK(t, err)
	if len(out.Runs) != 0 {
		t.Fatal("parked repair created a run", out.Runs)
	}
}
