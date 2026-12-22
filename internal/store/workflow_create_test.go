package store

import (
	"testing"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestWorkflowCreateClaimHasOneWinnerAndSurvivesReopen(t *testing.T) {
	t.Parallel()
	s := testStore(t)
	r, _ := accepted(t, s, "claim-create")
	other, err := Open(t.Context(), s.path, s.options)
	requireOK(t, err)
	start := make(chan struct{})
	wins := make(chan bool, 2)
	for _, db := range []*Store{s, other} {
		go func() {
			<-start
			won, err := db.ClaimWorkflowCreate(t.Context(), r.ID)
			if err != nil {
				t.Error(err)
			}
			wins <- won
		}()
	}
	close(start)
	if a, b := <-wins, <-wins; a == b {
		t.Fatal("claim had zero or two winners", a, b)
	}
	requireOK(t, other.Close())
	path, options := s.path, s.options
	requireOK(t, s.Close())
	reopened, err := Open(t.Context(), path, options)
	requireOK(t, err)
	defer func() { requireOK(t, reopened.Close()) }()
	fresh, err := reopened.ClaimWorkflowCreate(t.Context(), r.ID)
	requireOK(t, err)
	got, err := reopened.Run(t.Context(), r.ID)
	requireOK(t, err)
	if fresh || got.Origin.WorkflowName != nativebinding.WorkflowName(r.ID) || got.Origin.NativeUID() != "" || got.Status != stepmodel.RunQueued || got.Revision != r.Revision {
		t.Fatal("claim lost its dispatch boundary or changed verdict", fresh, got)
	}
	requireOK(t, reopened.BindWorkflow(t.Context(), stateport.Action{Actor: "operator"}, runBinding(got)))
}

func TestUnboundCreateFindingsAreDurableAndAtomic(t *testing.T) {
	t.Parallel()
	s := testStore(t)
	r, _ := accepted(t, s, "create-findings")
	finding := admissioncontract.Finding{Code: "create", Reason: "Workflow quota exceeded", Remedy: "Rerun the run after restoring quota."}
	input := stateport.UnboundFailure{RunID: r.ID, Reason: stateport.ReasonCreateRefused, Detail: "private diagnostic\nsecond line", Findings: []admissioncontract.Finding{finding}}
	requireOK(t, s.FailUnbound(t.Context(), stateport.Action{Actor: "operator"}, input))
	got, err := s.Run(t.Context(), r.ID)
	requireOK(t, err)
	if len(got.Findings) != 1 || got.Findings[0] != finding || got.Detail != input.Detail || got.Status != stepmodel.RunFailed {
		t.Fatal(got)
	}
	requireOK(t, s.FailUnbound(t.Context(), stateport.Action{Actor: "operator"}, input))
}

func TestWorkflowCreateResultSurvivesReopenWithoutChangingVerdict(t *testing.T) {
	t.Parallel()
	s := testStore(t)
	r, _ := accepted(t, s, "create-result")
	result := model.WorkflowCreateResult{Refused: true, Reason: "Workflow webhook unavailable", Detail: "webhook has no endpoints"}
	if err := s.RecordWorkflowCreateResult(t.Context(), r.ID, result); err == nil {
		t.Fatal("result without a claim accepted")
	}
	won, err := s.ClaimWorkflowCreate(t.Context(), r.ID)
	requireOK(t, err)
	if !won {
		t.Fatal("claim lost")
	}
	requireOK(t, s.RecordWorkflowCreateResult(t.Context(), r.ID, result))
	requireOK(t, s.RecordWorkflowCreateResult(t.Context(), r.ID, result))
	path, options := s.path, s.options
	requireOK(t, s.Close())
	reopened, err := Open(t.Context(), path, options)
	requireOK(t, err)
	defer func() { requireOK(t, reopened.Close()) }()
	got, err := reopened.Run(t.Context(), r.ID)
	requireOK(t, err)
	if got.Origin.WorkflowCreateResult != result || got.Status != r.Status || got.Revision != r.Revision || got.FinishedAt != nil {
		t.Fatal("dispatch evidence changed verdict or was lost", got)
	}
	altered := result
	altered.Detail = "different answer"
	if err := reopened.RecordWorkflowCreateResult(t.Context(), r.ID, altered); err == nil {
		t.Fatal("native evidence overwritten")
	}
}
