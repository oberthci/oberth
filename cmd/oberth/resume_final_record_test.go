package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"testing"
	"testing/synctest"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/argojob"
	argofake "github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/model"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/clock"
)

func TestResumeFinalDurableRecordCLIAndMCP(t *testing.T) {
	for _, transport := range []string{"CLI", "MCP"} {
		for _, code := range []int{0, 7} {
			t.Run(fmt.Sprintf("%s/exit%d", transport, code), func(t *testing.T) {
				checkFinalDurableResumeTransport(t, transport, code)
			})
		}
	}
}

func checkFinalDurableResumeTransport(t *testing.T, transport string, code int) {
	t.Helper()
	delivery := newDeliveryFixture(t)
	config, workflow := preparePatchChannel(t, delivery, io.Discard)
	configurePatchChannels(t, &config, workflow, delivery.o.c.clock.Now)
	native := &finalDurableResumeWorkflow{Workflows: config.Workflows}
	config.Workflows = native
	f := heldStatusFor(t, delivery.o, config, "abcdef1234567890abcdef1234567890")
	checkpointTransport(t, &f.config)
	f.pickUp(t)
	holds, err := f.observed.LiveHolds(t.Context(), f.run)
	if err != nil || len(holds) != 1 {
		t.Fatal(holds, err)
	}
	h := holds[0]
	native.hold = h
	checkDispatch := finalDurableResumeTransport(t, f, native, code)
	caller := f.caller()
	caller.CredentialID = "operator"
	app, out, diagnostic := fixtureCaller(t, f.svc.Bindings(), caller)
	server := liveLogAPI(t, f.svc.Bindings())
	synctest.Test(t, func(t *testing.T) {
		// A record is read while native recovery still runs. One that lands
		// after the last polled read is found when the budget ends.
		start, want := (clock.RealClock{}).Now(), 3250*time.Millisecond
		if code != 0 {
			native.after, want = start.Add(8400*time.Millisecond), 9*time.Second
		}
		var raw []byte
		if transport == "CLI" {
			if status := app.run(t.Context(), []string{"run", "resume", f.run.ID, "--step", h.Step, "--pod-uid", h.PodUID, "--hold-generation", "1", "--json"}); status != 0 {
				t.Fatal("CLI lost durable completion", status, out.String(), diagnostic.String())
			}
			raw = out.Bytes()
		} else {
			raw = heldStatusTool(t, server, "run_resume", resumeBudgetArgs(f, h))
		}
		var result apicontract.ResumeResult
		if err := json.Unmarshal(raw, &result); err != nil || result.Run != f.run.ID || result.Mode != "held" || result.Cycle != 1 {
			t.Fatal("lost dispatch identity", string(raw), err)
		}
		if elapsed := (clock.RealClock{}).Now().Sub(start); elapsed != want {
			t.Fatal("changed shared recovery budget", elapsed)
		}
	})
	checkDispatch()
	checkInstantResumeRecord(t, f, code)
}

type finalDurableResumeWorkflow struct {
	argojob.Workflows
	hold     model.LiveHold
	after    time.Time
	complete func(context.Context)
}

func (w *finalDurableResumeWorkflow) Get(ctx context.Context, name string, opts meta.GetOptions) (*wf.Workflow, error) {
	native, err := w.Workflows.Get(ctx, name, opts)
	if w.complete != nil && !(clock.RealClock{}).Now().Before(w.after) {
		complete := w.complete
		w.complete = nil
		complete(ctx)
	}
	return native, err
}

func finalDurableResumeTransport(t *testing.T, f *heldStatusFixture, native *finalDurableResumeWorkflow, code int) func() {
	t.Helper()
	pods := f.config.Pods.(*argofake.Pods)
	previous := pods.ExecFunc
	dispatches, completed := 0, false
	pods.ExecFunc = func(ctx context.Context, q argojob.ExecRequest) error {
		if dispatches > 0 {
			return errors.New(`container not found ("main")`)
		}
		if q.Command[1] != "rerun" {
			return previous(ctx, q)
		}
		dispatches++
		native.complete = func(ctx context.Context) {
			// Store observation wins the race against native completion.
			h := native.hold
			h.State = "passed"
			if code != 0 {
				h.State = "failed"
			}
			h.Results = []model.HoldResult{{Generation: h.Generation, OperationID: "cycle-1", Outcome: h.State, ExitCode: code}}
			if err := f.svc.ReconcileHold(ctx, h); err != nil {
				t.Fatal(err)
			}
			completed = true
		}
		return errors.New("exec reply lost")
	}
	return func() {
		t.Helper()
		if dispatches != 1 || !completed || pods.Deletes != 0 {
			t.Fatal("completion not recorded or dispatch replayed", dispatches, completed, pods.Deletes)
		}
	}
}
