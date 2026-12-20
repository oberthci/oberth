package main

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/app"
	"github.com/oberthci/oberth/internal/gitport"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"github.com/oberthci/oberth/internal/workflowpolicy"
)

type liveFixSource struct{ serviceSource }

func (liveFixSource) DefaultFile(_ context.Context, _ string, path string) (gitport.Ref, gitport.File, error) {
	sha := strings.Repeat("c", 40)
	return gitport.Ref{Name: "refs/heads/main", ObjectSHA: sha, CommitSHA: sha}, gitport.File{}, &gitport.AbsentError{Path: path}
}

func TestLiveCommitPassIsNotPromotionOrReleaseEvidence(t *testing.T) {
	t.Run("clean build", func(t *testing.T) {
		f := newLiveFixFixture(t, false)
		f.recordCleanBuildEvidence(t)
		f.finishBuild(t)
		assertLiveFixEvidence(t, f, *f.run.CommitSHA, "", "")
	})
	t.Run("commit repair", func(t *testing.T) {
		f := newLiveFixFixture(t, false)
		f.park(t)
		if result := f.resume(t, "CLI"); result.Cycle != 1 || f.launches != 1 {
			t.Fatal("the commit was not the sole repair", result, f.launches)
		}
		f.finishBuild(t)
		assertLiveFixEvidence(t, f, *f.run.CommitSHA, publicerr.Forbidden, "An unassisted pass is required.")
		assertLiveFixEvidence(t, f, liveFixSHA, publicerr.NotFound, "")
	})
}

func (f *liveFixFixture) recordCleanBuildEvidence(t *testing.T) {
	t.Helper()
	db := f.o.c.store
	action := stateport.Action{Actor: "native"}
	sequence, err := db.BeginEvidence(t.Context(), action, stateport.EvidenceStart{RunID: f.run.ID, Nodes: 1})
	requireLiveFix(t, err)
	node := stateport.Node{NodeID: f.hold.NodeID, Path: f.hold.Step, Attempt: 1, Status: stepmodel.StepPassed,
		PodUID: f.hold.PodUID, PodName: f.hold.PodName, PodContinuity: true}
	requireLiveFix(t, db.PutNodes(t.Context(), action, stateport.NodeBatch{RunID: f.run.ID, Sequence: sequence, Nodes: []stateport.Node{node}}))
}

func (f *liveFixFixture) finishBuild(t *testing.T) {
	t.Helper()
	db := f.o.c.store
	r, err := db.Run(t.Context(), f.run.ID)
	requireLiveFix(t, err)
	requireLiveFix(t, db.Finish(t.Context(), stateport.Action{Actor: "operator"},
		stateport.RunUpdate{ID: r.ID, Revision: r.Revision, Status: stepmodel.RunPassed}))
}

func assertLiveFixEvidence(t *testing.T, f *liveFixFixture, sha string, promotionCode publicerr.Code, promotionReason string) {
	t.Helper()
	_, promotionErr := f.svc.PreparePromote(t.Context(), f.caller, apicontract.PromoteArgs{Repo: f.run.Repo, SHA: sha})
	request := app.Request{Repository: f.run.Repo, Release: true, Trigger: model.TriggerTag,
		Ref: gitport.Ref{Name: "refs/tags/v1.2.3", ObjectSHA: sha, CommitSHA: sha}, ReleaseHead: gitport.Ref{CommitSHA: sha}}
	facts, releaseErr := app.VerifiedReleaseFacts(t.Context(), request, workflowpolicy.ReleaseFile, f.o.c.store)
	if promotionCode == "" {
		requireLiveFix(t, promotionErr)
		requireLiveFix(t, releaseErr)
		if facts.BuildStatus != string(stepmodel.RunPassed) {
			t.Fatal("clean build did not supply release evidence", facts)
		}
		return
	}
	if problem := publicerr.Classify(promotionErr); promotionErr == nil || problem.Code() != promotionCode || promotionReason != "" && problem.Reason() != promotionReason {
		t.Error("wrong promotion decision for", sha, promotionErr)
	}
	var refusal *app.Refusal
	if !errors.As(releaseErr, &refusal) || refusal.Code != "release_build" || facts.BuildStatus != "" {
		t.Fatal("wrong release decision for", sha, facts, releaseErr)
	}
}
