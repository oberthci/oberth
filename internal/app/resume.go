package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/pkg/argoworkflow"
)

type resumeNative interface {
	PrepareResume(context.Context, stateport.Run, string, string) (nativebinding.ResumePlan, error)
	ApplyResume(context.Context, string) error
	ResumeFailed(context.Context, string, error) error
}

func (s *Submitter) ResumeRun(ctx context.Context, q service.ResumeRequest) (apicontract.ResumeResult, error) {
	var out apicontract.ResumeResult
	if err := s.begin(); err != nil {
		return out, err
	}
	defer s.tasks.Done()
	ctx, cancel := s.submissionContext(ctx)
	defer cancel()
	accepted, err := s.resumeAdmission(ctx, q)
	if err != nil {
		return out, err
	}
	accepted, plan, err := s.prepareResume(ctx, q.Run, accepted)
	if err != nil {
		return out, err
	}
	return s.acceptResume(ctx, accepted, plan)
}

// PrepareHeldCommit verifies the same admitted execution before a live repair.
func (s *Submitter) PrepareHeldCommit(ctx context.Context, q service.ResumeRequest) ([]sourcecontract.Binding, error) {
	accepted, err := s.resumeAdmission(ctx, q)
	if err != nil {
		return nil, err
	}
	view := accepted.Prepared.View()
	if view.SelectedFile != q.Run.Admission.SelectedFile {
		return nil, resumeChanged(nil, "selected_file")
	}
	if field := argoworkflow.ExecutionDifference(q.Run.Admission, view); field != "" {
		return nil, resumeChanged(nil, field)
	}
	return view.SourceBindings, nil
}

func (s *Submitter) resumeAdmission(ctx context.Context, q service.ResumeRequest) (stateport.Acceptance, error) {
	old := q.Run
	request := model.CIRequest{ReceiveID: q.ID, Repo: old.Repo, Ref: old.Ref, ObjectSHA: q.Commit, CommitSHA: &q.Commit, Actor: q.Actor, Trigger: model.TriggerBranch, Assist: new(old.Origin.AssistRequested), AssistDefault: old.Origin.AssistDefault, RequestedFile: old.Origin.RequestedFile}
	r, err := s.d.Resolver.ResolveStart(ctx, service.StartRequest{Request: request, RerunOf: old.ID})
	if err != nil {
		return stateport.Acceptance{}, err
	}
	r.Original, r.Assist = &old, new(old.Origin.AssistRequested)
	accepted, err := s.admit(ctx, r, s.d.Source, admitOptions{mode: "submit"})
	if err != nil {
		return stateport.Acceptance{}, resumeChanged(err, "")
	}
	accepted.Request = request
	return accepted, nil
}

// prepareResume is shared by explicit terminal resume and receive delivery.
// Admission and the live native plan are checked before any durable effect.
func (s *Submitter) prepareResume(ctx context.Context, old stateport.Run, accepted stateport.Acceptance) (stateport.Acceptance, nativebinding.ResumePlan, error) {
	var plan nativebinding.ResumePlan
	if field := argoworkflow.ExecutionDifference(old.Admission, accepted.Prepared.View()); field != "" {
		return accepted, plan, resumeChanged(nil, field)
	}
	native, ok := s.d.Native.(resumeNative)
	if !ok {
		return accepted, plan, refusal("config", nil)
	}
	view := accepted.Prepared.View()
	plan, err := native.PrepareResume(ctx, old, view.RunID, view.CommitSHA)
	if err != nil {
		return accepted, plan, err
	}
	prepared, err := argoworkflow.ResumeAdmission(accepted.Prepared, old.Admission)
	if err != nil {
		return accepted, plan, err
	}
	body, err := json.Marshal(plan)
	if err != nil {
		return accepted, plan, err
	}
	accepted.Prepared = prepared
	accepted.Resume = &model.RunOrigin{Assisted: true, ResumedFrom: old.ID, ResumeUID: old.Origin.NativeUID(), WorkflowName: old.Origin.WorkflowName, ResumePlan: body}
	return accepted, plan, nil
}

func (s *Submitter) acceptResume(ctx context.Context, accepted stateport.Acceptance, plan nativebinding.ResumePlan) (apicontract.ResumeResult, error) {
	var out apicontract.ResumeResult
	request := accepted.Request
	result, err := s.d.Service.Accept(ctx, stateport.BatchAcceptance{ReceiveID: request.ReceiveID, Repository: request.Repo, Actor: request.Actor, Runs: []stateport.Acceptance{accepted}})
	if err != nil {
		return out, err
	}
	if len(result.Runs) != 1 {
		return out, refusal("request", nil)
	}
	out = apicontract.ResumeResult{Run: result.Runs[0].ID, Mode: plan.Mode(), Detail: resumeReplyDetail(accepted.Resume.ResumedFrom, request.ObjectSHA, plan)}
	return out, s.dispatchResume(ctx, accepted.Prepared, out.Run)
}

func (s *Submitter) dispatchResume(ctx context.Context, prepared *admissioncontract.PreparedAdmission, id string) error {
	native := s.d.Native.(resumeNative) // prepareResume requires this before acceptance.
	if err := s.keep(ctx, prepared.View()); err != nil {
		return errors.Join(err, native.ResumeFailed(ctx, id, err))
	}
	return native.ApplyResume(ctx, id)
}

func resumeChanged(cause error, field string) error {
	problem := publicerr.New(publicerr.InvalidTransition, "pipeline changed; push for a full run", "Push the fix with -o oberth.run=1 for a full unassisted run.", cause)
	if field != "" {
		problem.Detail = "execution differs: " + field
	}
	if cause != nil {
		problem.Context = publicerr.Classify(cause).Context
	}
	return problem
}

func resumeReplyDetail(old, commit string, plan nativebinding.ResumePlan) string {
	detail := fmt.Sprintf("from %s at %s; %s; %d steps carried", old, commit[:8], plan.Mode(), len(plan.Carried))
	if len(plan.SecretSteps) > 0 {
		detail += "; secret steps on F after carried steps: " + strings.Join(plan.SecretSteps, ", ")
	}
	return detail
}
