package main

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/argojob"
	argofake "github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/clock"
)

func TestResumeServiceBudget(t *testing.T) {
	for _, complete := range []bool{true, false} {
		t.Run(map[bool]string{true: "late completion", false: "unreachable pod"}[complete], func(t *testing.T) {
			f, h := budgetResumeFixture(t, complete)
			synctest.Test(t, func(t *testing.T) { checkBudgetResumeService(t, f, h, complete) })
		})
	}
}

func checkBudgetResumeService(t *testing.T, f *heldStatusFixture, h model.LiveHold, complete bool) {
	t.Helper()
	call, err := f.svc.PrepareRunResume(t.Context(), f.caller(), resumeBudgetArgs(f, h))
	if err != nil {
		t.Fatal(err)
	}
	start := (clock.RealClock{}).Now()
	result, err := call(t.Context()) // The service supplies its real ten-second deadline.
	elapsed := (clock.RealClock{}).Now().Sub(start)
	if complete {
		if err != nil || result.Cycle != 1 || elapsed != 4*time.Second {
			t.Fatal("late receipt was not accepted", result, elapsed, err)
		}
	} else {
		if publicerr.Classify(err).Reason() != "fix dispatch unknown" || elapsed != 9*time.Second {
			t.Error("service exhausted its recording budget", elapsed, err)
		}
		assertBudgetUnknownRecord(t, f)
	}
}

func TestResumeBudgetCLIAndMCP(t *testing.T) {
	for _, transport := range []string{"CLI", "MCP"} {
		t.Run(transport, func(t *testing.T) {
			f, h := budgetResumeFixture(t, false)
			caller := f.caller()
			caller.CredentialID = "operator"
			app, out, diagnostic := fixtureCaller(t, f.svc.Bindings(), caller)
			server := liveLogAPI(t, f.svc.Bindings())
			synctest.Test(t, func(t *testing.T) {
				start := (clock.RealClock{}).Now()
				if transport == "CLI" {
					status := app.run(t.Context(), []string{"run", "resume", f.run.ID, "--step", h.Step, "--pod-uid", h.PodUID, "--hold-generation", "1", "--json"})
					text := out.String() + diagnostic.String()
					if status == 0 || !strings.Contains(text, "fix dispatch unknown") || strings.Contains(text, "Several problems") || strings.Contains(text, "database access failed") {
						t.Fatal("CLI lost clean unknown answer", status, text)
					}
				} else {
					checkHoldRefusalMCP(t, server, holdRefusalCase{name: "run_resume", args: resumeBudgetArgs(f, h), reason: "fix dispatch unknown", remedy: "Read the current hold before explicitly requesting another fix."})
				}
				if elapsed := (clock.RealClock{}).Now().Sub(start); elapsed != 9*time.Second {
					t.Fatal("transport used caller deadline", elapsed)
				}
				assertBudgetUnknownRecord(t, f)
			})
		})
	}
}

func resumeBudgetArgs(f *heldStatusFixture, h model.LiveHold) apicontract.RunResumeArgs {
	return apicontract.RunResumeArgs{ID: f.run.ID, Step: h.Step, PodUID: h.PodUID, HoldGeneration: h.Generation}
}

func assertBudgetUnknownRecord(t *testing.T, f *heldStatusFixture) {
	t.Helper()
	r, err := f.owner.c.store.Run(t.Context(), f.run.ID)
	if err != nil || len(r.Assistance.Cycles) != 1 {
		t.Fatal("missing dispatch cycle", r.Assistance, err)
	}
	if c := r.Assistance.Cycles[0]; c.Cause != "dispatch_unknown" || c.Outcome != "open" {
		t.Fatal("unknown dispatch was not checkpointed", c)
	}
}

func budgetResumeFixture(t *testing.T, complete bool) (*heldStatusFixture, model.LiveHold) {
	t.Helper()
	delivery := newDeliveryFixture(t)
	config, workflow := preparePatchChannel(t, delivery, io.Discard)
	configurePatchChannels(t, &config, workflow, delivery.o.c.clock.Now)
	native := &budgetResumeWorkflow{Workflows: config.Workflows, complete: complete}
	config.Workflows = native
	f := heldStatusFor(t, delivery.o, config, "abcdef1234567890abcdef1234567890")
	checkpointTransport(t, &f.config)
	f.pickUp(t)
	holds, err := f.observed.LiveHolds(t.Context(), f.run)
	if err != nil || len(holds) != 1 {
		t.Fatal(holds, err)
	}
	native.hold = holds[0]
	pods := f.config.Pods.(*argofake.Pods)
	transport := pods.ExecFunc
	pods.ExecFunc = func(ctx context.Context, q argojob.ExecRequest) error {
		if !native.started.IsZero() {
			return errors.New("container unreachable")
		}
		if q.Command[1] != "rerun" {
			return transport(ctx, q)
		}
		native.started = (clock.RealClock{}).Now()
		return errors.New("exec reply lost")
	}
	return f, holds[0]
}

type budgetResumeWorkflow struct {
	argojob.Workflows
	hold     model.LiveHold
	complete bool
	started  time.Time
}

func (w *budgetResumeWorkflow) Get(ctx context.Context, name string, opts meta.GetOptions) (*wf.Workflow, error) {
	native, err := w.Workflows.Get(ctx, name, opts)
	if err != nil || w.started.IsZero() || !w.complete || (clock.RealClock{}).Now().Sub(w.started) < 4*time.Second {
		return native, err
	}
	n := native.Status.Nodes[w.hold.NodeID]
	n.Phase = wf.NodeSucceeded
	receipt := `{"pod_uid":"` + w.hold.PodUID + `","generation":1,"outcome":"passed","result":{"generation":1,"operation_id":"cycle-1","outcome":"passed","exit_code":0}}`
	n.Outputs = &wf.Outputs{Parameters: []wf.Parameter{{Name: "oberth-hold-result", Value: wf.AnyStringPtr(receipt)}}}
	native.Status.Nodes[w.hold.NodeID] = n
	return native, nil
}
