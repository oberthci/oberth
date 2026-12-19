package main

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/argojob"
	argofake "github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stepmodel"
	"github.com/oberthci/oberth/internal/testwait"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// The held command exited 7 on its own; the container was killed OOMKilled/137
// only when the hold ended. run_get, run_logs and the CLI keep the command's exit
// as the reason and show the kill as failure evidence (#2592).
func TestHoldEndOOMKeepsCommandExitInReads(t *testing.T) {
	t.Parallel()
	f := newHeldStatusFixture(t)
	f.pickUp(t)
	f.endHoldWithOOM(t)
	f.finishObserved(t)
	server := liveLogAPI(t, f.svc.Bindings())
	var record apicontract.RunRecord
	if err := json.Unmarshal(heldStatusTool(t, server, "run_get", apicontract.RunGetArgs{ID: f.run.ID}), &record); err != nil {
		t.Fatal(err)
	}
	if record.Status != stepmodel.RunFailed || record.DisplayReason != "exited with code 7" || len(record.Steps) != 1 {
		t.Fatalf("run_get run reason: %+v", record.RunSummary)
	}
	checkHeldOOMRead(t, heldOOMRead{"run_get step", record.Steps[0].DisplayReason, record.Steps[0].Detail, []string{"Container main: OOMKilled exit 137", "command exited with code 7"}})
	// A reader without admin rights sees the typed facts instead of raw evidence.
	reader := f.caller()
	reader.Actor.Admin = false
	get, err := f.svc.PrepareRunGet(t.Context(), reader, apicontract.RunGetArgs{ID: f.run.ID})
	if err != nil {
		t.Fatal(err)
	}
	scoped, err := get(t.Context())
	if err != nil || len(scoped.Steps) != 1 {
		t.Fatal(scoped, err)
	}
	checkHeldOOMRead(t, heldOOMRead{"run_get without admin", scoped.Steps[0].DisplayReason, scoped.Steps[0].Detail, []string{"Pod OOMKilled exit 137", "command exited with code 7"}})
	var logs apicontract.LogResult
	if err := json.Unmarshal(heldStatusTool(t, server, "run_logs", apicontract.RunLogsArgs{ID: f.run.ID, Step: record.Steps[0].Path}), &logs); err != nil {
		t.Fatal(err)
	}
	checkHeldOOMRead(t, heldOOMRead{"run_logs", logs.Meta.Reason, logs.Meta.Detail, []string{"exceeding available memory"}})
	app, out, diagnostic := fixture(t, f.svc.Bindings())
	if code := app.run(t.Context(), []string{"run", "get", f.run.ID, "--detail"}); code != 0 {
		t.Fatal("CLI run get", code, diagnostic.String())
	}
	checkHeldOOMRead(t, heldOOMRead{"CLI run get", out.String(), out.String(), []string{"OOMKilled exit 137", "command exited with code 7"}})
}

// heldOOMRead is one surface's reason and detail with the evidence it must keep.
type heldOOMRead struct {
	view, reason, detail string
	evidence             []string
}

func checkHeldOOMRead(t *testing.T, r heldOOMRead) {
	t.Helper()
	if !strings.Contains(r.reason, "exited with code 7") || strings.Contains(r.reason, "out of memory") {
		t.Fatalf("%s lost the command exit: %q", r.view, r.reason)
	}
	for _, want := range r.evidence {
		if !strings.Contains(r.detail, want) {
			t.Fatalf("%s lost evidence %q: %q", r.view, want, r.detail)
		}
	}
}

// endHoldWithOOM ends the hold the way the incident did: the wrapper's receipt
// records the original exit, and the container's last state is OOMKilled/137.
func (f *heldStatusFixture) endHoldWithOOM(t *testing.T) {
	t.Helper()
	native := f.config.Workflows.(*patchWorkflows).Object
	n := native.Status.Nodes["node"]
	n.Phase, n.FinishedAt = wf.NodeFailed, meta.NewTime(f.owner.c.clock.Now())
	n.Outputs = &wf.Outputs{Parameters: []wf.Parameter{{Name: "oberth-hold-result", Value: wf.AnyStringPtr(`{"pod_uid":"held-pod-uid","generation":1,"original_exit":7,"reason":"hold released"}`)}}}
	native.Status.Phase, native.Status.Nodes[n.ID] = wf.WorkflowFailed, n
	pod := f.config.Pods.(*argofake.Pods).Object
	pod.Status.Phase = core.PodFailed
	pod.Status.ContainerStatuses = []core.ContainerStatus{{Name: "main", State: core.ContainerState{Terminated: &core.ContainerStateTerminated{Reason: "OOMKilled", ExitCode: 137,
		Message: "oberth-hold: command exited 7; held for a fix until 03:51 UTC; an agent can release the hold\n"}}}}
}

// finishObserved runs one observer pass whose terminal report reaches the service.
func (f *heldStatusFixture) finishObserved(t *testing.T) {
	t.Helper()
	ctx, cancel := testwait.Context(t)
	defer cancel()
	c := f.config
	c.Runs = heldObservationRuns{heldObservationRunStore: c.Runs, id: f.run.ID}
	finished := 0
	c.Reporter = heldFinishReporter{finished: func(ctx context.Context, id string, o argojob.Observation) error {
		defer cancel()
		finished++
		return f.svc.Finished(ctx, service.FinishedRun{RunID: id, Status: o.Status, NativePhase: &o.Phase, Reason: o.Reason, Detail: o.Detail, Failure: o.Failure, Diagnostic: o.Diagnostic})
	}}
	c.Logger = slog.New(heldObservationHandler{Handler: slog.DiscardHandler, stop: cancel})
	if err := newTestExecutor(t, c).Run(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal("observe ended hold", err)
	}
	if finished != 1 {
		t.Fatal("ended hold did not finish the run", finished, f.errors.String())
	}
}

type heldFinishReporter struct {
	finished func(context.Context, string, argojob.Observation) error
}

func (r heldFinishReporter) Finished(ctx context.Context, id string, o argojob.Observation) error {
	return r.finished(ctx, id, o)
}
func (heldFinishReporter) Held(context.Context, model.HeldNotice) error     { return nil }
func (heldFinishReporter) HoldResult(context.Context, model.LiveHold) error { return nil }
