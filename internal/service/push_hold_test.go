package service_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/service"
	ports "github.com/oberthci/oberth/internal/service/contracttest"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func pushHeldFixture(t *testing.T, defaults, own bool) (*fixture, apicontract.Caller) {
	t.Helper()
	f := heldFixture(t)
	f.holds.ResumeFunc = func(ctx context.Context, _ stateport.Run, _ model.LiveHold, q service.HoldResumption) error {
		if _, err := q.BeforeResume(ctx); err != nil {
			return err
		}
		return q.BeforeDispatch(ctx)
	}
	c := workerCaller()
	c.Actor.Scope = []string{":push", repository}
	f.store.Actors[c.Actor.Fingerprint] = c.Actor
	r := mustFixtureRun(t, f)
	r.Origin.AssistDefault = defaults
	r.Origin.Actor = c.Actor.Identity
	if !own {
		r.Origin.Actor = "other-worker"
	}
	f.store.native.SeedRun(r)
	holds := f.c.Holds.(ports.HoldExecFuncs)
	holds.PatchFunc = func(context.Context, stateport.Run, apicontract.RunPatchArgs) (apicontract.RunPatch, error) {
		return apicontract.RunPatch{}, nil
	}
	f.c.Holds = holds
	f.restart(t)
	return f, c
}

func pushHeldCall(t *testing.T, f *fixture, c apicontract.Caller, kind string) (func(context.Context) error, error) {
	t.Helper()
	switch kind {
	case "list":
		call, err := f.s.PrepareRunHoldList(t.Context(), c, apicontract.RunHoldListArgs{ID: runID})
		return func(ctx context.Context) error { _, err := call(ctx); return err }, err
	case "exec":
		call, err := f.s.PrepareRunHoldExec(t.Context(), c, apicontract.RunHoldExecArgs{ID: runID, Step: "build", Argv: []string{"diagnose", "build"}, Reason: "diagnose build"})
		return func(ctx context.Context) error { _, err := call(ctx); return err }, err
	case "abandon":
		call, err := f.s.PrepareRunHoldAbandon(t.Context(), c, apicontract.RunHoldAbandonArgs{ID: runID, Step: "build", Category: "infra"})
		return func(ctx context.Context) error { _, err := call(ctx); return err }, err
	case "cancel":
		call, err := f.s.PrepareRunCancel(t.Context(), c, apicontract.RunCancelArgs{ID: runID, Reason: "superseded"})
		return func(ctx context.Context) error { _, err := call(ctx); return err }, err
	case "resume":
		call, err := f.s.PrepareRunResume(t.Context(), c, apicontract.RunResumeArgs{ID: runID, Step: "build", PodUID: "pod-uid", HoldGeneration: 1})
		return func(ctx context.Context) error { _, err := call(ctx); return err }, err
	default:
		call, err := f.s.PrepareRunPatch(t.Context(), c, apicontract.RunPatchArgs{ID: runID})
		return func(ctx context.Context) error { _, err := call(ctx); return err }, err
	}
}

func TestPushOwnedHoldTools(t *testing.T) {
	for _, defaults := range []bool{false, true} {
		for _, own := range []bool{false, true} {
			for _, kind := range []string{"list", "exec", "resume", "patch", "abandon", "cancel"} {
				t.Run(fmt.Sprintf("%v/%v/%s", defaults, own, kind), func(t *testing.T) {
					checkPushHeldTool(t, defaults, own, kind)
				})
			}
		}
	}
}

func checkPushHeldTool(t *testing.T, defaults, own bool, kind string) {
	t.Helper()
	f, c := pushHeldFixture(t, defaults, own)
	call, err := pushHeldCall(t, f, c, kind)
	if err == nil {
		err = call(t.Context())
	}
	if own {
		if err != nil {
			t.Fatal("owned hold refused", err)
		}
	} else {
		requireCode(t, err, publicerr.Forbidden)
	}
}

func TestPushHoldRevokedAfterPreparation(t *testing.T) {
	for _, kind := range []string{"list", "exec", "resume", "patch", "abandon", "cancel"} {
		t.Run(kind, func(t *testing.T) {
			f, c := pushHeldFixture(t, false, true)
			call, err := pushHeldCall(t, f, c, kind)
			if err != nil {
				t.Fatal("owner did not prepare", err)
			}
			current := c.Actor
			current.Scope = []string{":push", neighboringRepository}
			f.store.Actors[c.Actor.Fingerprint] = current
			if err = call(t.Context()); err == nil {
				t.Fatal("revoked hold dispatched")
			}
		})
	}
}

func TestPushTerminalResumeStaysDenied(t *testing.T) {
	f, c := pushHeldFixture(t, false, true)
	r := mustFixtureRun(t, f)
	r.Status = stepmodel.RunFailed
	r.CommitSHA, r.ObjectSHA = new(strings.Repeat("b", 40)), strings.Repeat("b", 40)
	f.store.native.SeedRun(r)
	f.c.Git = resumeGit{f.c.Git, true}
	spy := &resumeStarterSpy{Starter: f.c.Starter}
	f.c.Starter = spy
	f.restart(t)
	call, err := f.s.PrepareRunResume(t.Context(), c, apicontract.RunResumeArgs{ID: runID, Commit: head})
	if err == nil {
		_, err = call(t.Context())
	}
	if spy.calls != 0 {
		t.Fatal("terminal API retry dispatched", spy.calls)
	}
	requireCode(t, err, publicerr.Forbidden)
}

func TestPushHoldAuditAndPreflightRemain(t *testing.T) {
	f, c := pushHeldFixture(t, false, true)
	f.holds.Execute = func(ctx context.Context, r stateport.Run, h model.LiveHold, q apicontract.RunHoldExecArgs) (apicontract.ExecResult, error) {
		checkInspectionAudit(ctx, t, f, h)
		return apicontract.ExecResult{}, nil
	}
	call, err := pushHeldCall(t, f, c, "exec")
	if err == nil {
		err = call(t.Context())
	}
	if err != nil {
		t.Fatal(err)
	}
	f.holds.Preflight = func() error { return publicerr.New(publicerr.Forbidden, "Secret route.", "Push a full run.", nil) }
	f.holds.Execute = func(context.Context, stateport.Run, model.LiveHold, apicontract.RunHoldExecArgs) (apicontract.ExecResult, error) {
		t.Fatal("secret-route refusal dispatched")
		return apicontract.ExecResult{}, nil
	}
	call, err = pushHeldCall(t, f, c, "exec")
	if err == nil {
		err = call(t.Context())
	}
	requireCode(t, err, publicerr.Forbidden)
}

func TestPushHoldRevokedAtDispatch(t *testing.T) {
	for _, kind := range []string{"exec", "resume"} {
		t.Run(kind, func(t *testing.T) { checkPushHoldDispatch(t, kind, false) })
	}
}
func TestPushHoldScopeReducedAtDispatch(t *testing.T) {
	for _, kind := range []string{"exec", "resume"} {
		t.Run(kind, func(t *testing.T) { checkPushHoldDispatch(t, kind, true) })
	}
}
func checkPushHoldDispatch(t *testing.T, kind string, reduced bool) {
	t.Helper()
	f, c := pushHeldFixture(t, false, !reduced)
	if reduced {
		c.Actor.Scope = []string{repository}
		f.store.Actors[c.Actor.Fingerprint] = c.Actor
	}
	revoke := func() {
		a := c.Actor
		a.Scope = []string{":push", neighboringRepository}
		if reduced {
			a.Scope = []string{":push", repository}
		}
		f.store.Actors[a.Fingerprint] = a
	}
	f.holds.Preflight = func() error { revoke(); return nil }
	f.holds.Execute = func(context.Context, stateport.Run, model.LiveHold, apicontract.RunHoldExecArgs) (apicontract.ExecResult, error) {
		t.Fatal("stale scope native exec dispatched")
		return apicontract.ExecResult{}, nil
	}
	f.holds.ResumeFunc = func(ctx context.Context, _ stateport.Run, _ model.LiveHold, q service.HoldResumption) error {
		if _, err := q.BeforeResume(ctx); err != nil {
			return err
		}
		revoke()
		return q.BeforeDispatch(ctx)
	}
	call, err := pushHeldCall(t, f, c, kind)
	if err != nil {
		t.Fatal(err)
	}
	if err = call(t.Context()); err == nil {
		t.Fatal("stale scope dispatch accepted")
	}
}

func TestPushHoldNativeSelectionRemains(t *testing.T) {
	for _, kind := range []string{"pod", "generation", "binding"} {
		t.Run(kind, func(t *testing.T) {
			f, c := pushHeldFixture(t, false, true)
			q := apicontract.RunResumeArgs{ID: runID, Step: "build", PodUID: "pod-uid", HoldGeneration: 1}
			switch kind {
			case "pod":
				q.PodUID = "stale"
			case "generation":
				q.HoldGeneration = 2
			case "binding":
				h := fixtureHold(runID)
				h.RunID = "other-run"
				f.holds.setLive(runID, []model.LiveHold{h})
			}
			f.holds.ResumeFunc = func(context.Context, stateport.Run, model.LiveHold, service.HoldResumption) error {
				t.Fatal("stale selection dispatched")
				return nil
			}
			call, err := f.s.PrepareRunResume(t.Context(), c, q)
			if _, err = execute(t.Context(), call, err); err == nil {
				t.Fatal("stale native selection accepted")
			}
		})
	}
}
func TestPushPatchRevokedDuringPage(t *testing.T) {
	f, c := pushHeldFixture(t, false, true)
	holds := f.c.Holds.(ports.HoldExecFuncs)
	holds.PatchFunc = func(context.Context, stateport.Run, apicontract.RunPatchArgs) (apicontract.RunPatch, error) {
		a := c.Actor
		a.Scope = []string{":push", neighboringRepository}
		f.store.Actors[a.Fingerprint] = a
		return apicontract.RunPatch{}, nil
	}
	f.c.Holds = holds
	f.restart(t)
	call, err := pushHeldCall(t, f, c, "patch")
	if err != nil {
		t.Fatal(err)
	}
	if err = call(t.Context()); err == nil {
		t.Fatal("revoked patch page delivered")
	}
}
func TestPushHoldForeignRepository(t *testing.T) {
	for _, kind := range []string{"list", "exec", "resume", "patch", "abandon", "cancel"} {
		t.Run(kind, func(t *testing.T) {
			f, c := pushHeldFixture(t, false, true)
			c.Actor.Scope = []string{":push", neighboringRepository}
			f.store.Actors[c.Actor.Fingerprint] = c.Actor
			call, err := pushHeldCall(t, f, c, kind)
			if err == nil {
				err = call(t.Context())
			}
			if err == nil {
				t.Fatal("foreign repository admitted")
			}
		})
	}
}
