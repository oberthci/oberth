package argojob_test

import (
	"encoding/json"
	"slices"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"github.com/oberthci/oberth/internal/store"
	"github.com/oberthci/oberth/pkg/argoworkflow"
)

func TestResumeExclusionWithoutCommandFailure(t *testing.T) {
	t.Parallel()
	in := resumeFixture(t, resumeDAG)
	root := in.Workflow.Status.Nodes[in.Workflow.Name]
	root.Children, root.OutboundNodes = nil, nil
	in.Workflow.Status.Nodes, in.Pods = wf.Nodes{root.ID: root}, nil
	observed, err := argojob.Project(t.Context(), argojob.Projection{Plan: in.Sealed.Plan, Workflow: in.Workflow})
	compositionOK(t, err)
	if observed.Status != stepmodel.RunFailed || observed.Failure != nil {
		t.Fatal("expected failed DAG without command failure", observed)
	}
	s, path := compositionStorePath(t)
	acceptResumeExclusion(t, s, in, observed)
	want := model.AssistanceExclusion{Reason: model.AssistanceResumed, Step: model.AssistanceUnknownStep}
	r, err := s.Run(t.Context(), in.RunID)
	compositionOK(t, err)
	if r.Origin.AssistanceExclusion != want || !r.Origin.HasAssistance() || r.Assistance.Count != 0 {
		t.Fatal("named DAG resume falsely identifies root command", r.Origin.AssistanceExclusion, want)
	}
	compositionOK(t, s.Finish(t.Context(), stateport.Action{}, stateport.RunUpdate{ID: r.ID, Revision: r.Revision, Status: stepmodel.RunPassed}))
	compositionOK(t, s.Close())
	reopened, err := store.Open(t.Context(), path, store.DefaultOptions(compositionClock))
	compositionOK(t, err)
	defer reopened.Close()
	r, err = reopened.Run(t.Context(), in.RunID)
	compositionOK(t, err)
	if r.Origin.AssistanceExclusion != want || !r.Origin.HasAssistance() || r.Assistance.Count != 0 {
		t.Fatal("finish or reopen changed unknown resume step", r.Origin.AssistanceExclusion, want)
	}
}

func acceptResumeExclusion(t *testing.T, s *store.Store, in argojob.ResumeInput, observed argojob.Observation) {
	t.Helper()
	plan, err := argojob.PlanResume(t.Context(), in)
	compositionOK(t, err)
	if !slices.Equal(plan.Remaining, []string{"a", "b", "c"}) {
		t.Fatal("expected all named commands to remain", plan.Remaining)
	}
	r := requestForProgress()
	registerCompositionRepository(t, s, r.Repo)
	p, err := admissioncontract.Seal(in.Sealed)
	compositionOK(t, err)
	_, err = s.AcceptBatch(t.Context(), stateport.BatchAcceptance{ReceiveID: r.ReceiveID, Repository: r.Repo, Actor: r.Actor, Runs: []stateport.Acceptance{{Request: r, Prepared: p}}})
	compositionOK(t, err)
	compositionOK(t, s.BindWorkflow(t.Context(), stateport.Action{Actor: r.Actor.Identity}, in.Predecessor))
	old, err := s.Run(t.Context(), in.Predecessor.RunID)
	compositionOK(t, err)
	compositionOK(t, s.Finish(t.Context(), stateport.Action{}, stateport.RunUpdate{ID: old.ID, Revision: old.Revision, Status: observed.Status, Failure: observed.Failure}))
	r.CommitSHA, r.ObjectSHA, r.ReceiveID = &in.Commit, in.Commit, "resume"
	fresh := compositionDocument(t, admissionInput{id: in.RunID, request: r, document: []byte(resumeDAG)})
	fresh, err = argoworkflow.ResumeAdmission(fresh, in.Sealed)
	compositionOK(t, err)
	body, err := json.Marshal(plan)
	compositionOK(t, err)
	origin := &model.RunOrigin{ResumedFrom: old.ID, ResumeUID: old.Origin.NativeUID(), WorkflowName: old.Origin.WorkflowName, Assisted: true, ResumePlan: body}
	_, err = s.AcceptBatch(t.Context(), stateport.BatchAcceptance{ReceiveID: r.ReceiveID, Repository: r.Repo, Actor: r.Actor, Runs: []stateport.Acceptance{{Request: r, Prepared: fresh, Resume: origin}}})
	compositionOK(t, err)
}
