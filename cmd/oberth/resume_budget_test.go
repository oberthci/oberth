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
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/clock"
)

func TestResumeServiceBudget(t *testing.T) {
	for _, complete := range []bool{true, false} {
		t.Run(map[bool]string{true: "late completion", false: "unreachable pod"}[complete], func(t *testing.T) {
			f, h, _ := budgetResumeFixture(t, complete)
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
		if publicerr.Classify(err).Reason() != "resume recorded without dispatch proof" || elapsed != 9*time.Second {
			t.Error("service exhausted its recording budget", elapsed, err)
		}
		assertBudgetUnknownRecord(t, f)
	}
}

func TestResumeBudgetCLIAndMCP(t *testing.T) {
	for _, mode := range []string{"unreachable", "blocked", "checking"} {
		for _, transport := range []string{"CLI", "MCP"} {
			t.Run(mode+"/"+transport, func(t *testing.T) {
				f, h, store := budgetResumeFixture(t, false)
				if mode != "unreachable" {
					exhaustResumeHelper(f, mode == "checking")
				}
				synctest.Test(t, func(t *testing.T) {
					start := (clock.RealClock{}).Now()
					checkBudgetTransport(t, f, h, transport)
					if elapsed := (clock.RealClock{}).Now().Sub(start); elapsed != 9*time.Second {
						t.Fatal("transport used caller deadline", elapsed)
					}
					assertBudgetUnknownRecord(t, f)
					if store.checkpoints != 1 {
						t.Fatal("checkpoint count", store.checkpoints)
					}
				})
			})
		}
	}
}

func checkBudgetTransport(t *testing.T, f *heldStatusFixture, h model.LiveHold, transport string) {
	t.Helper()
	caller := f.caller()
	caller.CredentialID = "operator"
	app, out, diagnostic := fixtureCaller(t, f.svc.Bindings(), caller)
	server := liveLogAPI(t, f.svc.Bindings())
	if transport == "CLI" {
		status := app.run(t.Context(), []string{"run", "resume", f.run.ID, "--step", h.Step, "--pod-uid", h.PodUID, "--hold-generation", "1", "--json"})
		text := out.String() + diagnostic.String()
		if status == 0 || !strings.Contains(text, "resume recorded without dispatch proof") || strings.Contains(text, "Several problems") || strings.Contains(text, "database access failed") {
			t.Fatal("CLI lost clean unknown answer", status, text)
		}
	} else {
		checkHoldRefusalMCP(t, server, holdRefusalCase{name: "run_resume", args: resumeBudgetArgs(f, h), reason: "resume recorded without dispatch proof", remedy: "Run oberth run wait " + f.run.ID + " --until held and do not send the patch again."})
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

func budgetResumeFixture(t *testing.T, complete bool) (*heldStatusFixture, model.LiveHold, *resumeBudgetStore) {
	t.Helper()
	delivery := newDeliveryFixture(t)
	config, workflow := preparePatchChannel(t, delivery, io.Discard)
	configurePatchChannels(t, &config, workflow, delivery.o.c.clock.Now)
	native := &budgetResumeWorkflow{Workflows: config.Workflows, complete: complete}
	config.Workflows = native
	store := &resumeBudgetStore{HoldStore: delivery.o.c.store}
	f := heldStatusForStore(t, &heldStatusFixture{owner: delivery.o, config: config}, "abcdef1234567890abcdef1234567890", store)
	checkpointTransport(t, &f.config)
	f.observe(t)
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
	return f, holds[0], store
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

// Count calls at the real store boundary; persisted state alone cannot detect duplicate writes.
type resumeBudgetStore struct {
	service.HoldStore
	reserves, dispatches, checkpoints int
	delay                             time.Duration
}

func (s *resumeBudgetStore) Assist(ctx context.Context, actor stateport.Action, q stateport.HoldAction) error {
	if q.Cycle != nil {
		switch q.Cycle.Operation {
		case "reserve":
			s.reserves++
		case "resume":
			s.dispatches++
		case "checkpoint":
			if q.Cycle.Cause == "dispatch_unknown" {
				s.checkpoints++
				(clock.RealClock{}).Sleep(s.delay)
			}
		}
	}
	return s.HoldStore.Assist(ctx, actor, q)
}

func exhaustResumeHelper(f *heldStatusFixture, checking bool) {
	pods := f.config.Pods.(*argofake.Pods)
	transport := pods.ExecFunc
	started := false
	pods.ExecFunc = func(ctx context.Context, q argojob.ExecRequest) error {
		if q.Command[1] == "rerun" {
			started = true
		}
		if started && q.Command[1] == "status" {
			if checking {
				_, err := io.WriteString(q.Err, "oberth-hold: {\"t\":\"held\",\"generation\":1,\"operation_id\":\"cycle-1\",\"checking\":true}\n")
				return err
			}
			<-ctx.Done()
			return ctx.Err()
		}
		return transport(ctx, q)
	}
}

func TestResumeExhaustedHelperRecordsOnce(t *testing.T) {
	for _, tc := range []struct {
		name                string
		caller, wait, write time.Duration
		checking            bool
	}{
		{name: "blocked", wait: 9 * time.Second, write: 750 * time.Millisecond},
		{name: "checking", wait: 9 * time.Second, write: 750 * time.Millisecond, checking: true},
		{name: "short caller", caller: 4 * time.Second, wait: 3 * time.Second, write: 750 * time.Millisecond},
		{name: "less than reserve", caller: 500 * time.Millisecond, write: 200 * time.Millisecond},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, h, store := budgetResumeFixture(t, false)
			store.delay = tc.write
			exhaustResumeHelper(f, tc.checking)
			synctest.Test(t, func(t *testing.T) {
				ctx := t.Context()
				if tc.caller > 0 {
					var cancel context.CancelFunc
					ctx, cancel = context.WithTimeout(ctx, tc.caller)
					defer cancel()
				}
				call, err := f.svc.PrepareRunResume(ctx, f.caller(), resumeBudgetArgs(f, h))
				if err != nil {
					t.Fatal(err)
				}
				start := (clock.RealClock{}).Now()
				result, err := call(ctx)
				elapsed := (clock.RealClock{}).Now().Sub(start)
				if result.Cycle != 1 || publicerr.Classify(err).Reason() != "resume recorded without dispatch proof" || elapsed != tc.wait+tc.write {
					t.Error("lost clean unknown answer or checkpoint budget", result, elapsed, err)
				}
				if store.reserves != 1 || store.dispatches != 1 || store.checkpoints != 1 {
					t.Error("resume was replayed or checkpointed twice", store.reserves, store.dispatches, store.checkpoints)
				}
				assertBudgetUnknownRecord(t, f)
			})
		})
	}
}
