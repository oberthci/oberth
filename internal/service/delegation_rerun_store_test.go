package service_test

import (
	"context"
	"testing"

	wfv1 "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestDelegatedReleaseCapPersistsAndSerializes(t *testing.T) {
	p := people(t)
	delegate(t, p, "release-rerun")
	p.f.c.Runs = p.state
	p.f.restart(t)
	request := model.CIRequest{ReceiveID: "initial", Repo: repository, Ref: "refs/tags/v1.0.0", ObjectSHA: head, CommitSHA: new(head), Actor: caller(), Trigger: model.TriggerTag}
	r := p.persistReleaseFailure(t.Context(), t, runID, service.StartRequest{Request: request})
	entered, proceed := make(chan struct{}), make(chan struct{})
	nextID := "abcdef02000000000000000000000002"
	p.f.starter.Start = func(ctx context.Context, q service.StartRequest) (apicontract.Receipt, error) {
		close(entered)
		<-proceed
		p.persistReleaseFailure(ctx, t, nextID, q)
		return apicontract.Receipt{ID: nextID, State: "started"}, nil
	}
	one, err := p.f.s.PrepareRunRerun(t.Context(), workerCaller(), apicontract.RunRerunArgs{ID: r.ID})
	if err != nil {
		t.Fatal(err)
	}
	two, err := p.f.s.PrepareRunRerun(t.Context(), workerCaller(), apicontract.RunRerunArgs{ID: r.ID})
	if err != nil {
		t.Fatal(err)
	}
	results := make(chan error, 2)
	go func() { _, e := one(t.Context()); results <- e }()
	<-entered
	go func() { _, e := two(t.Context()); results <- e }()
	close(proceed)
	first, second := <-results, <-results
	if (first == nil) == (second == nil) {
		t.Fatal("competing requests did not choose exactly one", first, second)
	}
	p.f.restart(t)
	assertRerunCap(t, p, nextID)
}

func (p *peopleFixture) persistReleaseFailure(ctx context.Context, t *testing.T, id string, q service.StartRequest) stateport.Run {
	t.Helper()
	request := q.Request
	plan := admissioncontract.Plan{Exact: true, Entries: []admissioncontract.PlanEntry{{Path: "build", Name: "VM test"}, {Path: "publish", Name: "publish", CredentialIntent: true}}}
	view := admissioncontract.PreparedView{Workflow: &wfv1.Workflow{}, SelectedFile: ".oberth/release.yaml", Repository: request.Repo, RunID: id, Ref: request.Ref, ObjectSHA: request.ObjectSHA, CommitSHA: *request.CommitSHA, Trigger: request.Trigger, Plan: plan}
	prepared, err := admissioncontract.Seal(view)
	if err != nil {
		t.Errorf("seal: %v", err)
		return stateport.Run{}
	}
	result, err := p.state.AcceptBatch(ctx, stateport.BatchAcceptance{ReceiveID: request.ReceiveID, Repository: request.Repo, Actor: request.Actor, Runs: []stateport.Acceptance{{Request: request, Prepared: prepared, Release: true, RerunOf: q.RerunOf}}})
	if err != nil {
		t.Errorf("accept: %v", err)
		return stateport.Run{}
	}
	r := result.Runs[0]
	steps := []stepmodel.RunStep{{Path: "build", Name: "VM test", Status: stepmodel.StepFailed, DisplayReason: "step deadline exceeded"}, {Path: "publish", Name: "publish", Status: stepmodel.StepSkipped}}
	if err = p.state.SaveProgress(ctx, id, stateport.Progress{Steps: steps}); err != nil {
		t.Errorf("progress: %v", err)
	}
	seq, err := p.state.BeginEvidence(ctx, stateport.Action{}, stateport.EvidenceStart{RunID: id, Nodes: 2})
	if err != nil {
		t.Errorf("begin evidence: %v", err)
	}
	nodes := []stateport.Node{{NodeID: "build", Path: "build", Attempt: 1, Status: stepmodel.StepFailed, Credential: new(false), Exit: new(1)}, {NodeID: "publish", Path: "publish", Attempt: 1, Status: stepmodel.StepSkipped, Credential: new(false)}}
	if err = p.state.PutNodes(ctx, stateport.Action{}, stateport.NodeBatch{RunID: id, Sequence: seq, Nodes: nodes}); err != nil {
		t.Errorf("record nodes: %v", err)
	}
	if err = p.state.CompleteEvidence(ctx, stateport.Action{}, stateport.EvidenceCompletion{RunID: id, Sequence: seq}); err != nil {
		t.Errorf("complete evidence: %v", err)
	}
	if err = p.state.Finish(ctx, stateport.Action{}, stateport.RunUpdate{ID: id, Revision: r.Revision, Status: stepmodel.RunFailed, Failure: &stepmodel.FailureRecord{Class: stepmodel.FailureAuthor, Retry: stepmodel.RetryHint{Action: stepmodel.RetryNone}}}); err != nil {
		t.Errorf("finish: %v", err)
	}
	return r
}
