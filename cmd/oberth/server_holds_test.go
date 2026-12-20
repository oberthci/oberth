package main

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

type holdNativeProbe struct {
	t                  *testing.T
	run                stateport.Run
	binding            nativebinding.RunBinding
	hold               model.LiveHold
	request            argojob.HoldExecRequest
	resumeRequest      argojob.HoldResumeRequest
	result             argojob.ExecResult
	found              bool
	findErr, nativeErr error
	effects            int
	abandons, goOns    int
	resumePatch        string
}

func newHoldProbe(t *testing.T) *holdNativeProbe {
	return &holdNativeProbe{t: t, found: true,
		run:     stateport.Run{RunSummary: stepmodel.RunSummary{ID: "admitted-run"}},
		binding: nativebinding.RunBinding{Workflow: nativebinding.Object{Namespace: "runs", Name: "native-workflow", UID: "workflow-uid"}, RepositoryID: 7, RunID: "admitted-run", Revision: sourcecontract.Revision{Repository: "team/widget", Commit: "exact-commit"}, Ref: "refs/heads/topic", Trigger: "branch", Identity: "sealed-identity", SpecSHA256: "sealed-spec"},
		hold:    model.LiveHold{HeldNotice: model.HeldNotice{Generation: 1, RunID: "admitted-run", Step: "build", NodeID: "selected-node", PodUID: "selected-pod-uid", HeldSince: time.Date(2026, 11, 18, 1, 0, 0, 0, time.UTC), SecondsAfterOpen: 300}, PodName: "selected-pod", RemainingMS: 1500, AvailabilityUnknown: true},
		result:  argojob.ExecResult{Stdout: "out", Stderr: "detail", Remedy: "Repair the generated output.", ExitCode: 23, Truncated: true},
	}
}
func (p *holdNativeProbe) Find(_ context.Context, r stateport.Run) (nativebinding.RunBinding, bool, error) {
	if !reflect.DeepEqual(r, p.run) {
		p.t.Fatal("run changed before native binding lookup")
	}
	return p.binding, p.found, p.findErr
}
func (p *holdNativeProbe) LiveHolds(ctx context.Context, r stateport.Run) ([]model.LiveHold, error) {
	b, found, err := p.Find(ctx, r)
	if err != nil || !found {
		return nil, err
	}
	p.check(b, p.hold)
	p.effects++
	return []model.LiveHold{p.hold}, p.nativeErr
}
func (p *holdNativeProbe) Abandon(_ context.Context, b nativebinding.RunBinding, h model.LiveHold) error {
	p.check(b, h)
	p.effects++
	p.abandons++
	return p.nativeErr
}
func (p *holdNativeProbe) HoldGoOn(_ context.Context, b nativebinding.RunBinding, h model.LiveHold) error {
	p.check(b, h)
	p.effects++
	p.goOns++
	return p.nativeErr
}
func (p *holdNativeProbe) HoldExec(_ context.Context, q argojob.HoldExecRequest) (argojob.ExecResult, error) {
	p.check(q.Binding, q.Hold)
	p.effects++
	p.request = q
	return p.result, p.nativeErr
}
func (p *holdNativeProbe) check(b nativebinding.RunBinding, h model.LiveHold) {
	p.t.Helper()
	if b != p.binding || !reflect.DeepEqual(h, p.hold) {
		p.t.Fatal("durable binding or selected live hold changed", b, h)
	}
}
func TestHoldNativeAdapterPreservesSelectionAndResult(t *testing.T) {
	fault := errors.New("native refusal")
	for _, err := range []error{nil, fault} {
		p := newHoldProbe(t)
		p.nativeErr = err
		h := heldRuns{p}
		rows, got := h.List(t.Context(), p.run)
		if !errors.Is(got, err) || len(rows) != 1 || !reflect.DeepEqual(rows[0], p.hold) {
			t.Fatal("native list changed", rows, got)
		}
		q := apicontract.RunHoldExecArgs{ID: p.run.ID, Step: "different-selector", Argv: []string{"printf", "value with spaces"}, TimeoutS: 37, Stdin: "patch input"}
		result, got := h.Exec(t.Context(), p.run, p.hold, service.HoldInspection{Args: q, BeforeExec: func(context.Context) error { return fault }})
		want := apicontract.ExecResult{Stdout: p.result.Stdout, Stderr: p.result.Stderr, Remedy: p.result.Remedy, ExitCode: 23, Truncated: true}
		if !errors.Is(got, err) || result != want {
			t.Fatal("native result changed", result, got)
		}
		if !reflect.DeepEqual(p.request.Command, q.Argv) || p.request.Timeout != 37*time.Second || p.request.Stdin != q.Stdin {
			t.Fatal("argv or timeout changed", p.request)
		}
		checkHoldAuditCallback(t, p.request, fault)
		if got = h.Abandon(t.Context(), p.run, p.hold); !errors.Is(got, err) || p.effects != 3 {
			t.Fatal("release did not use selected native hold", got, p.effects)
		}
	}
}

func checkHoldAuditCallback(t *testing.T, q argojob.HoldExecRequest, want error) {
	t.Helper()
	if q.BeforeExec == nil || !errors.Is(q.BeforeExec(t.Context()), want) {
		t.Fatal("native adapter lost inspection audit")
	}
}
func TestHoldNativeAdapterRefusesMissingBinding(t *testing.T) {
	for _, fault := range []error{nil, errors.New("lookup failed")} {
		p := newHoldProbe(t)
		p.found = false
		p.findErr = fault
		h := heldRuns{p}
		rows, listErr := h.List(t.Context(), p.run)
		if !errors.Is(listErr, fault) || len(rows) != 0 {
			t.Fatal("missing workflow changed list result", rows, listErr)
		}
		_, execErr := h.Exec(t.Context(), p.run, p.hold, service.HoldInspection{Args: apicontract.RunHoldExecArgs{Argv: []string{"true"}}})
		releaseErr := h.Abandon(t.Context(), p.run, p.hold)
		goOnErr := h.GoOn(t.Context(), p.run, p.hold)
		for _, err := range []error{execErr, releaseErr, goOnErr} {
			if err == nil || fault != nil && !errors.Is(err, fault) {
				t.Fatal("missing binding was not refused", err)
			}
		}
		if p.effects != 0 {
			t.Fatal("unbound hold reached native effects")
		}
	}
}

func (p *holdNativeProbe) HoldResume(_ context.Context, q argojob.HoldResumeRequest) error {
	p.resumeRequest = q
	p.check(q.Binding, q.Hold)
	p.resumePatch = q.Patch
	p.effects++
	return p.nativeErr
}

func (p *holdNativeProbe) RunPatch(_ context.Context, b nativebinding.RunBinding, q assistpatch.ReadRequest) (assistpatch.PageResult, error) {
	p.check(b, model.LiveHold{})
	return assistpatch.PageResult{}, nil
}

func (p *holdNativeProbe) PickupHold(_ context.Context, b nativebinding.RunBinding, h model.LiveHold, _ *int64) (time.Time, error) {
	p.check(b, h)
	return h.OpenBy, nil
}

func TestPatchOnlyNativeAdapter(t *testing.T) {
	p := newHoldProbe(t)
	patch := "diff --git a/a b/a\n--- a/a\n+++ b/a\n@@ -1 +1 @@\n-fail\n+pass\n"
	if err := (heldRuns{p}).Resume(t.Context(), p.run, p.hold, service.HoldResumption{Patch: patch, FromStep: "gen"}); err != nil {
		t.Fatal(err)
	}
	if p.resumePatch != patch || p.resumeRequest.FromStep != "gen" {
		t.Fatal("adapter lost submitted patch")
	}
}

func TestPatchOnlyCheckNotices(t *testing.T) {
	v := admissioncontract.PreparedView{Plan: admissioncontract.Plan{Entries: []admissioncontract.PlanEntry{{Name: "cache", HoldArmed: true, HoldPatchOnly: "shared storage"}, {Name: "lint", HoldArmed: true, HoldPatchOnly: "reads a secret"}, {Name: "ordinary"}, {Name: "unarmed", HoldPatchOnly: "shared storage"}}}}
	checks := inspectionChecks(v)
	if len(checks) != 3 || checks[0].Name != "native identity" || checks[1].State != "armed: patch-only (shared storage)" || checks[2].State != "armed: patch-only (reads a secret)" {
		t.Fatal(checks)
	}
}

func TestNativeReporterHoldWaitOfDisconnectedSession(t *testing.T) {
	f := newHeldStatusFixture(t)
	c := f.caller()
	c.Agent, c.Host, c.LeaseSession = "lane", "host", "disconnected"
	raw, err := json.Marshal(apicontract.RunWaitArgs{ID: f.run.ID, Until: "held"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.svc.CreateTask(t.Context(), c, "run_wait", raw); err != nil {
		t.Fatal(err)
	}
	if ok, err := f.svc.HoldListened(t.Context(), f.run.ID); err != nil || !ok {
		t.Fatal("expected a durable wait before consulting session presence", ok, err)
	}
	// The API regards a session that hasn't reconnected after restart as ended.
	f.owner.service = f.svc
	f.owner.c.api = liveLogAPI(t, f.svc.Bindings())
	reporter := nativeReporter{owner: f.owner}
	if ok, err := reporter.HoldListened(t.Context(), f.run.ID); err != nil || ok {
		t.Fatal("native observer counted a disconnected waiter", ok, err)
	}
}

func TestHoldNativeAdapterRoutesGoOn(t *testing.T) {
	for _, fault := range []error{nil, errors.New("go-on dispatch failed")} {
		p := newHoldProbe(t)
		p.nativeErr = fault
		err := (heldRuns{p}).GoOn(t.Context(), p.run, p.hold)
		if !errors.Is(err, fault) || p.goOns != 1 || p.abandons != 0 {
			t.Fatal("go-on did not use the selected native release", err, p.goOns, p.abandons)
		}
	}
}
