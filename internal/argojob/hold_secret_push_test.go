package argojob_test

import (
	"context"
	"testing"

	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/publicerr"
	statefake "github.com/oberthci/oberth/internal/stateport/fake"
)

// A repair reaches a secret step only when its caller passes the push check
// for the run's ref; a refusal keeps the check's own words and runs nothing.
func TestSecretStepRepairFollowsPushRight(t *testing.T) {
	for _, allowed := range []bool{true, false} {
		for _, action := range []string{"exec", "resume"} {
			name := action + "/refused"
			if allowed {
				name = action + "/allowed"
			}
			t.Run(name, func(t *testing.T) { checkSecretStepPushRight(t, action, allowed) })
		}
	}
}

func checkSecretStepPushRight(t *testing.T, action string, allowed bool) {
	t.Helper()
	f := liveResume(t)
	owner := f.config.Runs.(*statefake.Runs)
	r, err := owner.Run(t.Context(), f.request.Binding.RunID)
	compositionOK(t, err)
	r.Admission.Plan.Entries[0].SecretRoute = true
	owner.SeedRun(r)
	refusal := publicerr.New(publicerr.InvalidTransition, "secret step follows", "Ask an invented pusher to repair the hold.", nil)
	refusal.Detail = "This identity may not push to refs/heads/invented."
	checks := 0
	f.request.SecretPush = func(context.Context) error {
		checks++
		if allowed {
			return nil
		}
		return refusal
	}
	accepted, err := repairHeldStep(t, f, action)
	if checks == 0 {
		t.Fatal("repair before a secret step skipped the push check")
	}
	if allowed {
		if err != nil || !accepted {
			t.Fatal("caller who may push could not repair before a secret step", err, accepted)
		}
		return
	}
	p := publicerr.Classify(err)
	if err == nil || accepted || p.Reason() != "secret step follows" || p.Detail != refusal.Detail || p.Remedy() != refusal.Remedy() {
		t.Fatal("caller who may not push reached the secret step or lost the reason", err, accepted)
	}
}

// repairHeldStep runs one exec or resume and reports whether it was accepted.
func repairHeldStep(t *testing.T, f *liveResumeFixture, action string) (bool, error) {
	t.Helper()
	e := newTestExecutor(t, f.config)
	if action == "resume" {
		err := e.HoldResume(t.Context(), f.request)
		return f.writes > 0 || f.dispatches > 0, err
	}
	accepted := false
	f.pods.ExecFunc = actionableTransport(f, 1)
	_, err := e.HoldExec(t.Context(), argojob.HoldExecRequest{Binding: f.request.Binding, Hold: f.request.Hold, Command: []string{"repair"}, SecretPush: f.request.SecretPush, BeforeExec: func(context.Context) error { accepted = true; return nil }})
	return accepted, err
}

// Without a later secret step the push check is never asked.
func TestRepairWithoutSecretStepSkipsPushCheck(t *testing.T) {
	f := liveResume(t)
	f.request.SecretPush = func(context.Context) error {
		t.Fatal("push check asked without a secret step")
		return nil
	}
	compositionOK(t, newTestExecutor(t, f.config).HoldResume(t.Context(), f.request))
	if f.dispatches != 1 {
		t.Fatal("ordinary repair did not dispatch", f.dispatches)
	}
}
