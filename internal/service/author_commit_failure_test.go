package service

import (
	"testing"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestAuthorCommitRequiresFailedAnnotatedStep(t *testing.T) {
	for _, tc := range []struct {
		name, declared, failed string
		status                 stepmodel.StepStatus
		failure                *stepmodel.FailureRecord
		failedCount            int
		want                   bool
	}{
		{name: "root infrastructure", failure: &stepmodel.FailureRecord{Class: stepmodel.FailureInfrastructure}},
		{name: "root failed", status: stepmodel.StepFailed, want: true},
		{name: "root passed", status: stepmodel.StepPassed},
		{name: "root failure record", failure: &stepmodel.FailureRecord{Class: stepmodel.FailureAuthor}, failedCount: 1, want: true},
		{name: "named failure record", declared: "test", failure: &stepmodel.FailureRecord{Class: stepmodel.FailureAuthor, Step: "test"}, want: true},
		{name: "named failed step", declared: "test", failed: "test", status: stepmodel.StepFailed, want: true},
		{name: "other failed step", declared: "build", failed: "test", status: stepmodel.StepFailed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := stateport.Run{Admission: admissioncontract.PreparedView{Plan: admissioncontract.Plan{Entries: []admissioncontract.PlanEntry{{Path: tc.declared, HoldRefusal: admissioncontract.HoldAuthorCommit}}}}}
			r.Failure, r.Failed = tc.failure, tc.failedCount
			if tc.status != "" {
				r.Steps = []stepmodel.RunStep{{Path: tc.failed, Status: tc.status}}
			}
			if got := authorCommitFailure(r); got != tc.want {
				t.Fatalf("authorCommitFailure=%t want %t", got, tc.want)
			}
		})
	}
}

func TestAuthorCommitInfrastructureNextUsesRerun(t *testing.T) {
	r := stateport.Run{HasAdmission: true, Admission: admissioncontract.PreparedView{Plan: admissioncontract.Plan{Entries: []admissioncontract.PlanEntry{{HoldRefusal: admissioncontract.HoldAuthorCommit}}}}}
	r.Status = stepmodel.RunFailed
	r.Failure = &stepmodel.FailureRecord{Class: stepmodel.FailureInfrastructure}
	next := runNext(r, r.RunSummary, holdSnapshot{}, nextPermissions{push: true, rerun: true})
	if next.Name != "run_rerun" || failedRunAdvice(r, nil, next) != "No hold recorded. Rerun for a full unassisted run." {
		t.Fatalf("root infrastructure failure lost its rerun advice: %+v", next)
	}
	r.Origin.ReviewOnly = true
	if next := runNext(r, r.RunSummary, holdSnapshot{}, nextPermissions{push: true, rerun: true}); next.Name != "run_logs" {
		t.Fatal("review-only failure should not suggest an ordinary rerun", next)
	}
}
