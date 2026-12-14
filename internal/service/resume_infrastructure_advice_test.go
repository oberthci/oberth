package service_test

import (
	"github.com/oberthci/oberth/internal/stepmodel"
	"testing"
)

func TestInfrastructureFailureAdviceDoesNotAskForFixCommit(t *testing.T) {
	f := setup(t)
	r := seedResumeAdvice(f)
	f.requireResumeAdvice(t, caller(), r, pushResumeAdvice)
	r.Failure = &stepmodel.FailureRecord{Class: stepmodel.FailureInfrastructure, Retry: stepmodel.RetryHint{Action: stepmodel.RetryRerun}}
	f.store.native.SeedRun(r)
	f.store.native.SeedSteps(r.ID, []stepmodel.RunStep{{Path: "test", Status: stepmodel.StepFailed}})
	f.requireResumeAdvice(t, caller(), r, plainRerunAdvice)
}
