package app

import (
	"context"
	"strings"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/sourcecontract"
)

// PrepareSchedule admits a reusable parent. Deferred findings cannot authorize
// a Workflow which the native controller may create without another admission.
func (s *Submitter) PrepareSchedule(ctx context.Context, r Request) (*admissioncontract.PreparedAdmission, error) {
	if strings.Contains(r.Ref.Name, "{{") {
		err := refusal("schedule_ref", nil)
		err.Ref = r.Ref.Name
		return nil, err
	}
	r.RunID, r.Trigger = "", model.TriggerSchedule
	run, err := s.admit(ctx, r, s.d.Source, admitOptions{mode: admissioncontract.ModeInspect})
	if err != nil {
		return nil, err
	}
	view := run.Prepared.View()
	var failures []admissioncontract.Finding
	for _, f := range view.Findings {
		if !f.Advisory {
			failures = append(failures, f)
		}
	}
	if len(failures) > 0 {
		return nil, &Refusal{Code: "prepare", Problems: failures}
	}
	if err := ValidateScheduleExpressions(view.Workflow.Spec); err != nil {
		return nil, err
	}
	return run.Prepared, nil
}

// PrepareScheduledChild decides authority from fresh server facts for the exact
// scheduled commit. Its native parent carries no conditioned principal.
func (s *Submitter) PrepareScheduledChild(ctx context.Context, v admissioncontract.PreparedView, repositoryID int64) (*admissioncontract.PreparedAdmission, error) {
	r := Request{RepositoryID: repositoryID, Repository: v.Repository, RunID: v.RunID, Ref: sourcecontract.Ref{Name: v.Ref, ObjectSHA: v.ObjectSHA, CommitSHA: v.CommitSHA}, File: v.ScheduleFile(), Trigger: model.TriggerSchedule, ScheduleEntry: v.ScheduleEntry, Notify: v.Plan.Notify, Actor: actor.Actor{Identity: "schedule", AuthMethod: "system"}}
	run, err := s.admit(ctx, r, s.d.Source, admitOptions{mode: admissioncontract.ModeSubmit, scheduledChild: true})
	return run.Prepared, err
}
