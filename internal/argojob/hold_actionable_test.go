package argojob_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
	statefake "github.com/oberthci/oberth/internal/stateport/fake"
	"github.com/oberthci/oberth/internal/stepmodel"
	core "k8s.io/api/core/v1"
)

func TestHoldActionsWaitForNativeRunning(t *testing.T) {
	f := liveResume(t)
	owner := f.config.Runs.(*statefake.Runs)
	r, err := owner.Run(t.Context(), f.request.Binding.RunID)
	compositionOK(t, err)
	r.Status = stepmodel.RunQueued
	owner.SeedRun(r)
	w := f.config.Workflows.(*fake.Workflows).Object
	n := w.Status.Nodes[f.request.Hold.NodeID]
	n.Phase = wf.NodePending
	w.Status.Nodes[n.ID] = n
	e := argojob.New(f.config)
	rows, err := e.Holds(t.Context(), f.request.Binding)
	compositionOK(t, err)
	if len(rows) != 0 {
		t.Fatal("Pending native node offered an actionable hold", rows)
	}
	assertHoldActionsRefuse(t, f, e)
	n.Phase = wf.NodeRunning
	w.Status.Nodes[n.ID] = n
	for generation := int64(1); generation <= 3; generation++ {
		t.Run(fmt.Sprint(generation), func(t *testing.T) {
			f.accepted = false
			f.pods.ExecFunc = actionableTransport(f, generation)
			rows, err := e.Holds(t.Context(), f.request.Binding)
			compositionOK(t, err)
			if len(rows) != 1 || rows[0].Generation != generation || rows[0].PodUID != f.request.Hold.PodUID {
				t.Fatal("Running native node did not offer the same hold", rows)
			}
			f.request.Hold = rows[0]
			execActionableHold(t, f, e)
			compositionOK(t, e.HoldResume(t.Context(), f.request))
			current, err := owner.Run(t.Context(), r.ID)
			compositionOK(t, err)
			if f.dispatches != int(generation) || f.writes != int(generation) || current.Assistance.Count != generation || current.Status != stepmodel.RunQueued || f.pods.Deletes != 0 {
				t.Fatal("immediate cycle lost identity, acceptance or dispatch", current, f.dispatches, f.writes)
			}
		})
	}
}

func execActionableHold(t *testing.T, f *liveResumeFixture, e *argojob.Executor) {
	t.Helper()
	before := false
	_, err := e.HoldExec(t.Context(), argojob.HoldExecRequest{Binding: f.request.Binding, Hold: f.request.Hold, Command: []string{"repair"}, BeforeExec: func(ctx context.Context) error {
		before = true
		owner := f.config.Runs.(*statefake.Runs)
		r, err := owner.Run(ctx, f.request.Binding.RunID)
		if err != nil {
			return err
		}
		h := f.request.Hold
		return owner.Assist(ctx, stateport.Action{Actor: "operator"}, stateport.HoldAction{RunID: r.ID, Step: h.Step, NodeID: h.NodeID, PodUID: h.PodUID, Kind: "cycle", Revision: r.Revision, Argv: []string{"repair"}, TimeoutS: 60, Cycle: &stateport.AssistCycleChange{Operation: "exec", NativeUID: f.request.Binding.Workflow.UID, Generation: h.Generation}})
	}})
	compositionOK(t, err)
	if !before {
		t.Fatal("inspection skipped its acceptance fence")
	}
}

func actionableTransport(f *liveResumeFixture, generation int64) func(context.Context, argojob.ExecRequest) error {
	return func(_ context.Context, q argojob.ExecRequest) error {
		_, id := frameIdentity(q.Command)
		reply := map[string]any{"t": "held", "generation": generation, "operation_id": id, "heldSince": f.request.Hold.HeldSince, "ttl": 1200, "remaining_ms": 60000, "original_exit": 7}
		switch q.Command[1] {
		case "exec":
			reply["t"], reply["code"] = "exit", 0
		case "rerun":
			f.dispatches++
			f.accepted = true
			reply["t"] = "rerunning"
		}
		_, _ = fmt.Fprint(q.Err, "oberth-hold: ")
		return json.NewEncoder(q.Err).Encode(reply)
	}
}

func assertHoldActionsRefuse(t *testing.T, f *liveResumeFixture, e *argojob.Executor) {
	t.Helper()
	before := false
	_, err := e.HoldExec(t.Context(), argojob.HoldExecRequest{Binding: f.request.Binding, Hold: f.request.Hold, Command: []string{"repair"}, BeforeExec: func(context.Context) error { before = true; return nil }})
	checkHoldActionRefusal(t, err)
	checkHoldActionRefusal(t, e.HoldResume(t.Context(), f.request))
	if before || f.writes != 0 || f.dispatches != 0 {
		t.Fatal("unavailable hold crossed the acceptance fence", before, f.writes, f.dispatches)
	}
}

func checkHoldActionRefusal(t *testing.T, err error) {
	t.Helper()
	p := publicerr.Classify(err)
	if err == nil || len([]rune(p.Reason())) > 40 || len([]rune(p.Remedy())) > 120 || !strings.Contains(p.Remedy(), "current generation") || strings.Contains(p.Remedy(), "unassisted") {
		t.Fatal("hold refusal lost bounded hold-specific guidance", err)
	}
}

func TestHoldActionsRefuseChangedAttempt(t *testing.T) {
	for _, change := range []string{"stale generation", "replaced Pod", "expired hold", "unarmed step", "missing receipt", "changed spec", "secret step", "terminal run"} {
		t.Run(change, func(t *testing.T) {
			f := liveResume(t)
			// Retain the old informer identity while the live Pod is replaced.
			f.config.Cache.(*fake.Cache).PodObjects = []*core.Pod{f.pods.Object.DeepCopy()}
			changeQueuedNativeHold(t, f, change)
			w := f.config.Workflows.(*fake.Workflows).Object
			switch change {
			case "missing receipt":
				w.Status.Nodes["gone"] = wf.NodeStatus{ID: "gone", Name: w.Name + ".gone", Type: wf.NodeTypePod, Phase: wf.NodeSucceeded}
			case "changed spec":
				w.Spec.Parallelism = new(int64(2))
			case "secret step", "terminal run":
				owner := f.config.Runs.(*statefake.Runs)
				r, err := owner.Run(t.Context(), f.request.Binding.RunID)
				compositionOK(t, err)
				if change == "secret step" {
					r.Admission.Plan.Entries[0].SecretRoute = true
				} else {
					r.Status = stepmodel.RunFailed
				}
				owner.SeedRun(r)
			}
			e := argojob.New(f.config)
			rows, err := e.Holds(t.Context(), f.request.Binding)
			compositionOK(t, err)
			if change == "stale generation" {
				if len(rows) != 1 || rows[0].Generation != 2 {
					t.Fatal("new generation was not offered", rows)
				}
			} else if len(rows) != 0 {
				t.Fatal("unactionable hold was offered", rows)
			}
			assertHoldActionsRefuse(t, f, e)
		})
	}
}
