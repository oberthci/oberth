package fake_test

import (
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stateport/fake"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestResumeExclusionFailureIdentity(t *testing.T) {
	for _, tc := range []struct {
		name, step string
		failure    *stepmodel.FailureRecord
	}{
		{"missing", model.AssistanceUnknownStep, nil},
		{"named", "build", &stepmodel.FailureRecord{Class: stepmodel.FailureAuthor, Step: "build", Name: "build"}},
		{"root", "", &stepmodel.FailureRecord{Class: stepmodel.FailureAuthor, Name: "root"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := fake.NewRuns(func() time.Time { return time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC) })
			f.SeedRepository(stateport.Repository{Upstream: "origin", Name: "team/repo", Canonical: "origin/team/repo"})
			r := model.CIRequest{ReceiveID: "resume", Repo: "origin/team/repo", Ref: "refs/heads/topic", ObjectSHA: strings.Repeat("a", 40), CommitSHA: new(strings.Repeat("a", 40)), Actor: actor.Actor{Identity: "operator", AuthMethod: "cert"}, Trigger: model.TriggerBranch}
			f.SeedRun(stateport.Run{RunSummary: stepmodel.RunSummary{ID: "predecessor", Repo: r.Repo, Ref: r.Ref, Status: stepmodel.RunFailed, Failure: tc.failure}, Origin: model.RunOrigin{WorkflowUID: "uid", WorkflowName: "workflow"}})
			input := stateport.Acceptance{Request: r, Prepared: runAdmission(t, "successor", r), Resume: &model.RunOrigin{ResumedFrom: "predecessor", ResumeUID: "uid", WorkflowName: "workflow", Assisted: true}}
			out, err := f.AcceptBatch(t.Context(), stateport.BatchAcceptance{ReceiveID: r.ReceiveID, Repository: r.Repo, Actor: r.Actor, Runs: []stateport.Acceptance{input}})
			if err != nil {
				t.Fatal(err)
			}
			if len(out.Runs) != 1 || !out.Fresh {
				t.Fatal("expected one accepted successor", out)
			}
			got := out.Runs[0]
			want := model.AssistanceExclusion{Reason: model.AssistanceResumed, Step: tc.step}
			if got.Origin.AssistanceExclusion != want || !got.Origin.HasAssistance() || got.Assistance.Count != 0 {
				t.Fatal("fake resume did not preserve failure identity", got.Origin.AssistanceExclusion, want)
			}
		})
	}
}
