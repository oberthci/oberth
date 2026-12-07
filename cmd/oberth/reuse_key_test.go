package main

import (
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/app"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"github.com/oberthci/oberth/internal/stateport"
	statefake "github.com/oberthci/oberth/internal/stateport/fake"
	"github.com/oberthci/oberth/internal/stepmodel"
	"github.com/oberthci/oberth/internal/workflowpolicy"
)

func TestReleaseBuildReuseRequiresExactCommit(t *testing.T) {
	t.Parallel()
	commit := strings.Repeat("a", 40)
	repo := "origin/team/widget"
	history := statefake.NewRuns(func() time.Time { return time.Time{} })
	history.SeedRun(stateport.Run{RunSummary: stepmodel.RunSummary{ID: "build", Repo: repo, Ref: "refs/heads/main", CommitSHA: &commit, Status: stepmodel.RunPassed}, Origin: model.RunOrigin{RunCause: model.RunCause{Trigger: model.TriggerBranch}}, HasAdmission: true, Admission: admissioncontract.PreparedView{SelectedFile: workflowpolicy.BuildFile}})
	request := app.Request{Repository: repo, Release: true, Trigger: model.TriggerTag, Ref: sourcecontract.Ref{Name: "refs/tags/v1.2.3", ObjectSHA: commit, CommitSHA: commit}, ReleaseHead: sourcecontract.Ref{Name: "refs/heads/main", ObjectSHA: commit, CommitSHA: commit}}
	facts, err := app.VerifiedReleaseFacts(t.Context(), request, workflowpolicy.ReleaseFile, history)
	if err != nil || facts.BuildStatus != string(stepmodel.RunPassed) {
		t.Fatal(facts, err)
	}
	request.Ref.CommitSHA = strings.Repeat("b", 40)
	request.Ref.ObjectSHA = request.Ref.CommitSHA
	facts, err = app.VerifiedReleaseFacts(t.Context(), request, workflowpolicy.ReleaseFile, history)
	if err == nil || facts.BuildStatus != "" {
		t.Fatal("new commit reused release build evidence", facts, err)
	}
}
