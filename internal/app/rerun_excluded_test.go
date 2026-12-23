package app_test

import (
	"context"
	"reflect"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/app"
	"github.com/oberthci/oberth/internal/app/fake"
	"github.com/oberthci/oberth/internal/gitport"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/service"
	servicecontract "github.com/oberthci/oberth/internal/service/contracttest"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestPassedExcludedRerunBecomesFreshEvidence(t *testing.T) {
	t.Parallel()
	f, svc, previous := passedExcludedRerunFixture(t)
	call, err := svc.PrepareRunRerun(t.Context(), movingCaller(), apicontract.RunRerunArgs{ID: previous.ID})
	landedOK(t, err)
	if f.creates.Load() != 1 {
		t.Fatal("preparing a rerun submitted execution")
	}
	out, err := call(t.Context())
	landedOK(t, err)
	current, err := f.runs.Run(t.Context(), out.ID)
	landedOK(t, err)
	assertExcludedRerunSource(t, previous, current)
	current = finishExcludedRerun(t, f, current.ID, false)
	rows, err := service.LatestBuild(t.Context(), f.runs, current.Repo, *current.CommitSHA)
	landedOK(t, err)
	if len(rows) != 1 || rows[0].ID != current.ID || rows[0].Status != stepmodel.RunPassed || rows[0].Origin.HasAssistance() {
		t.Fatal("fresh full rerun did not become evidence", rows)
	}
	stored, err := f.runs.Run(t.Context(), previous.ID)
	landedOK(t, err)
	if !reflect.DeepEqual(stored, previous) || f.creates.Load() != 2 {
		t.Fatal("rerun changed the excluded predecessor or started extra execution")
	}
	refused, err := svc.PrepareRunRerun(t.Context(), movingCaller(), apicontract.RunRerunArgs{ID: current.ID})
	if err == nil || refused != nil || publicerr.Classify(err).Code() != publicerr.InvalidTransition || publicerr.Classify(err).Reason() != "The run is already evidence." {
		t.Fatal("fresh evidence was rerunnable or lost its explanation", err)
	}
}

func assertExcludedRerunSource(t *testing.T, previous, current stateport.Run) {
	t.Helper()
	if current.ID == previous.ID || current.Origin.RerunOf != previous.ID || current.Origin.NativeUID() == previous.Origin.NativeUID() || current.Origin.HasAssistance() || current.Origin.AssistanceExclusion.Reason != "" {
		t.Fatal("rerun retained the predecessor's identity or exclusion", current.Origin)
	}
	if current.ObjectSHA != previous.ObjectSHA || *current.CommitSHA != *previous.CommitSHA || current.Admission.SelectedFile != previous.Admission.SelectedFile || !reflect.DeepEqual(current.Admission.Plan, previous.Admission.Plan) {
		t.Fatal("rerun changed commit or plan", current.Admission)
	}
}

func passedExcludedRerunFixture(t *testing.T) (*fixture, *service.Service, stateport.Run) {
	t.Helper()
	f := newFixture(t)
	useNativeAssist(t, f, true)
	f.d.AssistDefault = true
	f.d.Resolver = fake.StartResolver{Resolve: func(ctx context.Context, q service.StartRequest) (app.Request, error) {
		r, err := resolveStart(ctx, q)
		r.RunID = "aaaaaaaa000000000000000000000001"
		if q.RerunOf != "" {
			old, readErr := f.runs.Run(ctx, q.RerunOf)
			r.RunID, r.Original, err = "aaaaaaaa000000000000000000000002", &old, readErr
		}
		return r, err
	}}
	wiring := f.new(t)
	out, err := wiring.StartRun(t.Context(), startRequest("original", request()))
	landedOK(t, err)
	previous := finishExcludedRerun(t, f, out.ID, true)
	if !previous.Origin.HoldExcluded || previous.Origin.AssistanceExclusion.Reason != model.AssistancePodReplaced || previous.Assistance.Count != 0 {
		t.Fatal("real store did not exclude the replaced pod", previous.Origin)
	}
	ports := newServicePorts(t, f.runs, wiring)
	ports.Git = servicecontract.GitFuncs{ResolveRefFunc: func(context.Context, string, string) (gitport.Ref, error) {
		return gitport.Ref{Name: previous.Ref, ObjectSHA: previous.ObjectSHA, CommitSHA: *previous.CommitSHA}, nil
	}}
	svc, err := service.New(t.Context(), ports)
	landedOK(t, err)
	t.Cleanup(func() { landedOK(t, svc.Shutdown(context.Background())) })
	return f, svc, previous
}

func finishExcludedRerun(t *testing.T, f *fixture, id string, replaced bool) stateport.Run {
	t.Helper()
	r, err := f.runs.Run(t.Context(), id)
	landedOK(t, err)
	if len(r.Admission.Plan.Entries) != 1 || !r.Admission.Plan.Entries[0].HoldArmed {
		t.Fatal("fixture did not arm its step", r.Admission.Plan)
	}
	sequence, err := f.runs.BeginEvidence(t.Context(), stateport.Action{}, stateport.EvidenceStart{RunID: id, Nodes: 1})
	landedOK(t, err)
	node := stateport.Node{NodeID: "build", Path: r.Admission.Plan.Entries[0].Path, Attempt: 1, Status: stepmodel.StepPassed, Credential: new(false), Exit: new(0), PodUID: "pod-" + id, PodContinuity: true, PodReplaced: replaced}
	landedOK(t, f.runs.PutNodes(t.Context(), stateport.Action{}, stateport.NodeBatch{RunID: id, Sequence: sequence, Nodes: []stateport.Node{node}}))
	landedOK(t, f.runs.CompleteEvidence(t.Context(), stateport.Action{}, stateport.EvidenceCompletion{RunID: id, Sequence: sequence}))
	return finishAssistRun(t, f, id, stepmodel.RunPassed)
}
