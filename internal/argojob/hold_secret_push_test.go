package argojob_test

import (
	"context"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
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

// A patch-only hold on a secret-reading step reruns that same step with the
// caller's repair: the push check decides, as for a later secret step.
func TestPatchOnlySecretStepAsksPushCheck(t *testing.T) {
	f := liveResume(t)
	owner := f.config.Runs.(*statefake.Runs)
	r, err := owner.Run(t.Context(), f.request.Binding.RunID)
	compositionOK(t, err)
	if r.Admission.Plan.Entries[0].Path != f.request.Hold.Step {
		t.Fatal("fixture: entry 0 is not the held step", r.Admission.Plan.Entries[0].Path, f.request.Hold.Step)
	}
	r.Admission.Plan.Entries[0].SecretRoute = true
	r.Admission.Plan.Entries[0].HoldPatchOnly = "reads a secret"
	owner.SeedRun(r)
	checks := 0
	f.request.SecretPush = refusedPush(&checks)
	err = newTestExecutor(t, f.config).HoldResume(t.Context(), f.request)
	if checks == 0 || err == nil || f.writes != 0 || f.dispatches != 0 {
		t.Fatal("patch-only secret step reran without the push check", checks, err, f.writes, f.dispatches)
	}
}

// A later step that holds a credential needs the push check even when its
// frozen plan entry names no secret route.
func TestLaterCredentialStepAsksPushCheck(t *testing.T) {
	f := liveResume(t)
	laterPlanStep(t, f, admissioncontract.PlanEntry{CredentialIntent: true})
	checks := 0
	f.request.SecretPush = refusedPush(&checks)
	err := newTestExecutor(t, f.config).HoldResume(t.Context(), f.request)
	if checks == 0 || err == nil || f.writes != 0 || f.dispatches != 0 {
		t.Fatal("repair reached a later credential step without the push check", checks, err, f.writes, f.dispatches)
	}
}

// Reading the patch of a hold before a later secret step runs nothing, so it
// needs no push right; the patch's own secret check still applies.
func TestPatchReadBeforeLaterSecretStep(t *testing.T) {
	f, _ := patchNative(t)
	laterPlanStep(t, f, admissioncontract.PlanEntry{SecretRoute: true})
	resolved := false
	f.config.PatchSecrets = func(context.Context, stateport.Run) ([][]byte, error) {
		resolved = true
		return [][]byte{[]byte("invented secret value")}, nil
	}
	got, err := newTestExecutor(t, f.config).RunPatch(t.Context(), f.request.Binding, assistpatch.ReadRequest{})
	if err != nil || !resolved || !strings.Contains(got.Patch, "reviewable edit") || f.writes != 0 || f.dispatches != 0 {
		t.Fatal("patch read before a later secret step was refused or changed the run", got, err, resolved, f.writes, f.dispatches)
	}
}

func refusedPush(checks *int) func(context.Context) error {
	return func(context.Context) error {
		*checks++
		return publicerr.New(publicerr.InvalidTransition, "secret step follows", "Ask an invented pusher to repair the hold.", nil)
	}
}

// laterPlanStep adds a pending step after the held one to the frozen plan.
func laterPlanStep(t *testing.T, f *liveResumeFixture, e admissioncontract.PlanEntry) {
	t.Helper()
	owner := f.config.Runs.(*statefake.Runs)
	r, err := owner.Run(t.Context(), f.request.Binding.RunID)
	compositionOK(t, err)
	e.Path, e.Name, e.Template = "publish", "publish", r.Admission.Plan.Entries[0].Template
	r.Admission.Plan.Entries = append(r.Admission.Plan.Entries, e)
	owner.SeedRun(r)
}
