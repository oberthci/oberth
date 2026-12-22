package argojob_test

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
	statefake "github.com/oberthci/oberth/internal/stateport/fake"
	"github.com/oberthci/oberth/internal/stepmodel"
	core "k8s.io/api/core/v1"
)

func TestHoldActionsWaitForNativeRunning(t *testing.T) {
	f := liveResume(t)
	f.pods.ExecFunc = actionableTransport(f, 1)
	owner := f.config.Runs.(*statefake.Runs)
	r, err := owner.Run(t.Context(), f.request.Binding.RunID)
	compositionOK(t, err)
	r.Status = stepmodel.RunQueued
	owner.SeedRun(r)
	w := f.config.Workflows.(*fake.Workflows).Object
	n := w.Status.Nodes[f.request.Hold.NodeID]
	n.Phase = wf.NodePending
	w.Status.Nodes[n.ID] = n
	e := newTestExecutor(t, f.config)
	rows, err := e.Holds(t.Context(), f.request.Binding)
	compositionOK(t, err)
	f.request.Hold = checkListedHold(t, rows, "starting")
	assertHoldActionsRefuse(t, f, e, model.HoldRetryRemedy)
	n.Phase = wf.NodeRunning
	w.Status.Nodes[n.ID] = n
	for generation := int64(1); generation <= 3; generation++ {
		t.Run(fmt.Sprint(generation), func(t *testing.T) {
			f.accepted = false
			f.pods.ExecFunc = actionableTransport(f, generation)
			rows, err := e.Holds(t.Context(), f.request.Binding)
			compositionOK(t, err)
			h := checkListedHold(t, rows, "")
			if h.Generation != generation || h.PodUID != f.request.Hold.PodUID {
				t.Fatal("Running native node did not offer the same hold", h)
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
		reply := map[string]any{"t": "held", "generation": generation, "operation_id": id, "heldSince": f.request.Hold.HeldSince, "offered_at": f.request.Hold.HeldSince, "ttl": 1200, "remaining_ms": 60000, "opened_ms": 1200000, "original_exit": 7}
		switch q.Command[1] {
		case "exec":
			reply["t"], reply["code"] = "exit", 0
		case "release":
			reply["t"] = "closed"
		case "rerun":
			f.dispatches++
			f.accepted = true
			reply["t"] = "rerunning"
		}
		_, _ = fmt.Fprint(q.Err, "oberth-hold: ")
		return json.NewEncoder(q.Err).Encode(reply)
	}
}

func assertHoldActionsRefuse(t *testing.T, f *liveResumeFixture, e *argojob.Executor, remedy string) {
	t.Helper()
	before := false
	_, err := e.HoldExec(t.Context(), argojob.HoldExecRequest{Binding: f.request.Binding, Hold: f.request.Hold, Command: []string{"repair"}, BeforeExec: func(context.Context) error { before = true; return nil }})
	checkHoldActionRefusal(t, err, remedy)
	checkHoldActionRefusal(t, e.HoldResume(t.Context(), f.request), remedy)
	if before || f.writes != 0 || f.dispatches != 0 {
		t.Fatal("unavailable hold crossed the acceptance fence", before, f.writes, f.dispatches)
	}
}

func checkHoldActionRefusal(t *testing.T, err error, remedy string) {
	t.Helper()
	p := publicerr.Classify(err)
	if err == nil || len([]rune(p.Reason())) > 40 || len([]rune(p.Remedy())) > 120 || p.Remedy() != remedy {
		t.Fatal("hold refusal lost bounded hold-specific guidance", err)
	}
}

func TestHoldActionsRefuseChangedAttempt(t *testing.T) {
	for _, change := range []string{"stale generation", "replaced Pod", "expired hold", "unarmed step", "missing receipt", "changed spec", "secret step", "result consumed", "terminal run"} {
		t.Run(change, func(t *testing.T) {
			f := liveResume(t)
			f.pods.ExecFunc = actionableTransport(f, 1)
			// Retain the old informer identity while the live Pod is replaced.
			f.config.Cache.(*fake.Cache).PodObjects = []*core.Pod{f.pods.Object.DeepCopy()}
			changeQueuedNativeHold(t, f, change)
			changeHoldEligibility(t.Context(), t, f, change)
			e := newTestExecutor(t, f.config)
			checkChangedHoldListing(t, f, e, change)
			remedy := model.HoldAbandonRemedy
			switch change {
			case "stale generation", "replaced Pod":
				remedy = model.HoldGoneRemedy
			case "missing receipt":
				remedy = finishingWaitRemedy
			}
			if change == "missing receipt" {
				execActionableHold(t, f, e)
				checkHoldActionRefusal(t, e.HoldResume(t.Context(), f.request), remedy)
			} else {
				assertHoldActionsRefuse(t, f, e, remedy)
			}
		})
	}
}

func TestHoldResolvedDefaultsRemainActionable(t *testing.T) {
	f := liveResume(t)
	f.pods.ExecFunc = actionableTransport(f, 1)
	owner := f.config.Runs.(*statefake.Runs)
	r, err := owner.Run(t.Context(), f.request.Binding.RunID)
	compositionOK(t, err)
	r.Admission.Workflow.Spec.TemplateDefaults = &wf.Template{Container: &core.Container{Env: []core.EnvVar{{Name: "BUILD_VERSION", Value: "{{workflow.parameters.oberth-trigger}}"}}}}
	owner.SeedRun(r)
	w := f.config.Workflows.(*fake.Workflows).Object
	w.Spec.TemplateDefaults = r.Admission.Workflow.Spec.TemplateDefaults.DeepCopy()
	w.Spec.TemplateDefaults.Container.Env[0].Value = "branch"
	e := newTestExecutor(t, f.config)
	rows, err := e.Holds(t.Context(), f.request.Binding)
	compositionOK(t, err)
	f.request.Hold = checkListedHold(t, rows, "")
	if rows[0].Detail != "" {
		t.Fatal("resolved defaults advertised a difference", rows)
	}
	// A real edit still refuses both actions before their acceptance fences,
	// and the same field detail survives listing and the action refusal.
	w.Spec.TemplateDefaults.Container.Env[0].Value = "tampered"
	rows, err = e.Holds(t.Context(), f.request.Binding)
	compositionOK(t, err)
	h := checkListedHold(t, rows, "pipeline changed")
	const detail = "live spec differs: spec.templateDefaults.container.env[0].value"
	if h.Detail != detail {
		t.Fatal("hold list lost the changed field", h)
	}
	assertHoldActionsRefuse(t, f, e, model.HoldAbandonRemedy)
	if err := e.HoldResume(t.Context(), f.request); err == nil || publicerr.Classify(err).Detail != detail {
		t.Fatal("hold action lost the changed field", err)
	}
}

func TestHoldRefusesUnsupportedDefaultResolution(t *testing.T) {
	for _, test := range []struct {
		name, tag, resolved string
	}{
		{"expression", "{{=sprig.upper('branch')}}", "BRANCH"},
		{"workflow name", "{{workflow.name}}", ""},
		{"unknown parameter", "{{workflow.parameters.not-sealed}}", "unsealed"},
		{"unknown tag", "{{unknown}}", "unsealed"},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := liveResume(t)
			f.pods.ExecFunc = actionableTransport(f, 1)
			owner := f.config.Runs.(*statefake.Runs)
			r, err := owner.Run(t.Context(), f.request.Binding.RunID)
			compositionOK(t, err)
			r.Admission.Workflow.Spec.TemplateDefaults = &wf.Template{Container: &core.Container{Env: []core.EnvVar{
				{Name: "TRIGGER", Value: "{{workflow.parameters.oberth-trigger}}"},
				{Name: "OTHER", Value: test.tag},
			}}}
			owner.SeedRun(r)
			w := f.config.Workflows.(*fake.Workflows).Object
			w.Spec.TemplateDefaults = r.Admission.Workflow.Spec.TemplateDefaults.DeepCopy()
			w.Spec.TemplateDefaults.Container.Env[0].Value = "branch"
			e := newTestExecutor(t, f.config)
			rows, err := e.Holds(t.Context(), f.request.Binding)
			compositionOK(t, err)
			f.request.Hold = checkListedHold(t, rows, "")
			resolved := test.resolved
			if test.tag == "{{workflow.name}}" {
				resolved = w.Name
			}
			w.Spec.TemplateDefaults.Container.Env[1].Value = resolved
			rows, err = e.Holds(t.Context(), f.request.Binding)
			compositionOK(t, err)
			h := checkListedHold(t, rows, "pipeline changed")
			if h.Detail != "live spec differs: spec.templateDefaults.container.env[1].value" {
				t.Fatal("hold list lost the changed field", h)
			}
			assertHoldActionsRefuse(t, f, e, model.HoldAbandonRemedy)
		})
	}
}

func TestSecretHoldRemainsListedAndCanBeAbandoned(t *testing.T) {
	f := liveResume(t)
	nativeHeldSiblings(t, f)
	f.pods.ExecFunc = actionableTransport(f, 1)
	owner := f.config.Runs.(*statefake.Runs)
	r, err := owner.Run(t.Context(), f.request.Binding.RunID)
	compositionOK(t, err)
	r.Admission.Plan.Entries[1].SecretRoute = true
	owner.SeedRun(r)
	e := newTestExecutor(t, f.config)
	rows, err := e.Holds(t.Context(), f.request.Binding)
	compositionOK(t, err)
	// The hold is offered; each action asks whether its caller may reach the
	// secret step, and an action without that check is refused.
	if len(rows) != 1 || !rows[0].Actionable || rows[0].Reason != "" || rows[0].Generation != 1 {
		t.Fatal("hold before a secret step was hidden or blocked for every caller", rows)
	}
	f.request.Hold = rows[0]
	assertHoldActionsRefuse(t, f, e, model.HoldAbandonRemedy)
	released := 0
	transport := f.pods.ExecFunc
	f.pods.ExecFunc = func(ctx context.Context, q argojob.ExecRequest) error {
		if q.Command[1] == "release" {
			released++
		}
		return transport(ctx, q)
	}
	compositionOK(t, e.Abandon(t.Context(), f.request.Binding, rows[0]))
	if released != 1 || f.writes != 0 || f.dispatches != 0 || f.pods.Deletes != 0 {
		t.Fatal("abandon did not release the held attempt exactly once", released, f.writes, f.dispatches)
	}
}

func TestPendingHoldExecRefusesWithLiveHelper(t *testing.T) {
	f := liveResume(t)
	f.pods.ExecFunc = actionableTransport(f, 1)
	w := f.config.Workflows.(*fake.Workflows).Object
	n := w.Status.Nodes[f.request.Hold.NodeID]
	n.Phase = wf.NodePending
	w.Status.Nodes[n.ID] = n
	assertHoldActionsRefuse(t, f, newTestExecutor(t, f.config), model.HoldRetryRemedy)
}

func changeHoldEligibility(ctx context.Context, t *testing.T, f *liveResumeFixture, change string) {
	t.Helper()
	w := f.config.Workflows.(*fake.Workflows).Object
	switch change {
	case "missing receipt":
		w.Status.Nodes["gone"] = wf.NodeStatus{ID: "gone", Name: w.Name + ".gone", Type: wf.NodeTypePod, Phase: wf.NodeSucceeded}
	case "changed spec":
		w.Spec.Parallelism = new(int64(2))
	case "secret step", "result consumed", "terminal run":
		owner := f.config.Runs.(*statefake.Runs)
		r, err := owner.Run(ctx, f.request.Binding.RunID)
		compositionOK(t, err)
		switch change {
		case "secret step":
			r.Admission.Plan.Entries[0].SecretRoute = true
		case "result consumed":
			r.Admission.Plan.Entries[0].ResultConsumed = true
		case "terminal run":
			r.Status = stepmodel.RunFailed
		}
		owner.SeedRun(r)
	}
}

func checkListedHold(t *testing.T, rows []model.LiveHold, reason string) model.LiveHold {
	t.Helper()
	if len(rows) != 1 {
		t.Fatal("verified hold was hidden", rows)
	}
	h := rows[0]
	if h.Actionable != (reason == "") || h.Reason != reason || h.AvailabilityUnknown || h.Generation < 1 {
		t.Fatal("hold has incorrect live availability", h)
	}
	if len([]rune(h.Reason)) > 40 {
		t.Fatal("hold reason exceeds its budget", h.Reason)
	}
	return h
}

func checkChangedHoldListing(t *testing.T, f *liveResumeFixture, e *argojob.Executor, change string) {
	t.Helper()
	rows, err := e.Holds(t.Context(), f.request.Binding)
	compositionOK(t, err)
	switch change {
	case "replaced Pod":
		if len(rows) != 0 {
			t.Fatal("replaced Pod was listed", rows)
		}
	case "stale generation":
		h := checkListedHold(t, rows, "")
		if h.Generation != 2 {
			t.Fatal("new generation was not offered", h)
		}
	default:
		reasons := map[string]string{"expired hold": "hold expired", "unarmed step": "held step cannot resume", "missing receipt": "run is still finishing", "changed spec": "pipeline changed", "secret step": "", "result consumed": "result consumed", "terminal run": "run cannot resume"}
		checkListedHold(t, rows, reasons[change])
	}
}

func TestHoldBesideRunningPodAllowsExecThenResume(t *testing.T) {
	f := liveResume(t)
	nativeHeldSiblings(t, f)
	sibling := f.config.Pods.(heldSiblings).second
	sibling.Status.ContainerStatuses = nil
	f.pods.ExecFunc = actionableTransport(f, 1)
	e := newTestExecutor(t, f.config)
	rows, err := e.Holds(t.Context(), f.request.Binding)
	compositionOK(t, err)
	h := checkListedHold(t, rows, "")
	if !h.Actionable {
		t.Fatal("running sibling blocked the held cell", h)
	}
	f.request.Hold = h
	execActionableHold(t, f, e)
	// Native completion alone is insufficient: preserve the durable receipt fence.
	sibling.Status.Phase = core.PodSucceeded
	w := f.config.Workflows.(*fake.Workflows).Object
	n := w.Status.Nodes["other"]
	n.Phase = wf.NodeSucceeded
	w.Status.Nodes[n.ID] = n
	rows, err = e.Holds(t.Context(), f.request.Binding)
	compositionOK(t, err)
	blocked := checkListedHold(t, rows, "run is still finishing")
	if blocked.Detail != "Sibling step other has no durable final receipt" {
		t.Errorf("missing sibling receipt was not attributed to its step: %q", blocked.Detail)
	}
	checkHoldActionRefusal(t, e.HoldResume(t.Context(), f.request), finishingWaitRemedy)
	owner := f.config.Runs.(*statefake.Runs)
	owner.SeedNodes(f.request.Binding.RunID, []stateport.Node{{NodeID: n.ID, PodUID: string(sibling.UID), Status: stepmodel.StepPassed}})
	rows, err = e.Holds(t.Context(), f.request.Binding)
	compositionOK(t, err)
	f.request.Hold = checkListedHold(t, rows, "")
	compositionOK(t, e.HoldResume(t.Context(), f.request))
	if f.dispatches != 1 || f.writes != 1 || f.pods.Deletes != 0 {
		t.Fatal("finished sibling did not permit one in-place resume", f.dispatches, f.writes, f.pods.Deletes)
	}
}

func TestSiblingWaitDoesNotHideUnsafeHold(t *testing.T) {
	for _, change := range []string{"changed spec", "secret step", "result consumed", "terminal run", "expired hold", "stale generation", "replaced Pod"} {
		t.Run(change, func(t *testing.T) {
			f := liveResume(t)
			nativeHeldSiblings(t, f)
			f.config.Pods.(heldSiblings).second.Status.ContainerStatuses = nil
			f.pods.ExecFunc = actionableTransport(f, 1)
			changeQueuedNativeHold(t, f, change)
			changeHoldEligibility(t.Context(), t, f, change)
			before := false
			_, err := newTestExecutor(t, f.config).HoldExec(t.Context(), argojob.HoldExecRequest{Binding: f.request.Binding, Hold: f.request.Hold, Command: []string{"repair"}, BeforeExec: func(context.Context) error { before = true; return nil }})
			if err == nil || before || publicerr.Classify(err).Reason() != unsafeHoldReason(change) {
				t.Fatal("sibling masked an unsafe hold", change, err, before)
			}
		})
	}
}

func unsafeHoldReason(change string) string {
	return map[string]string{
		"missing receipt":  "run is still finishing",
		"changed spec":     "pipeline changed",
		"secret step":      model.HoldSecretStepReason,
		"result consumed":  "result consumed",
		"terminal run":     "run cannot resume",
		"expired hold":     "hold expired",
		"stale generation": "hold generation changed",
		"replaced Pod":     "hold pod changed",
	}[change]
}

func TestHoldResumeKeepsStoreErrorRemedy(t *testing.T) {
	f := liveResume(t)
	f.pods.ExecFunc = actionableTransport(f, 1)
	conflict := publicerr.New(publicerr.Conflict, "run revision changed", "Read the run again, then retry.", nil)
	f.request.BeforeResume = func(context.Context) (string, error) { return "", conflict }
	err := newTestExecutor(t, f.config).HoldResume(t.Context(), f.request)
	if p := publicerr.Classify(err); err == nil || p.Remedy() != "Read the run again, then retry." || p.Remedy() == model.HoldAbandonRemedy {
		t.Fatal("store conflict lost its own remedy", err)
	}
	if f.dispatches != 0 {
		t.Fatal("refused acceptance dispatched", f.dispatches)
	}
}

func TestHoldExecRefusesWithoutRecordingFence(t *testing.T) {
	f := liveResume(t)
	f.pods.ExecFunc = actionableTransport(f, 1)
	execs := 0
	transport := f.pods.ExecFunc
	f.pods.ExecFunc = func(ctx context.Context, q argojob.ExecRequest) error {
		if len(q.Command) > 1 && q.Command[1] == "exec" {
			execs++
		}
		return transport(ctx, q)
	}
	e := newTestExecutor(t, f.config)
	_, err := e.HoldExec(t.Context(), argojob.HoldExecRequest{Binding: f.request.Binding, Hold: f.request.Hold, Command: []string{"repair"}})
	if err == nil || execs != 0 || publicerr.Classify(err).Reason() != "inspection recording is required" {
		t.Fatal("unrecorded inspection dispatched", execs, err)
	}
	// The same live hold is executable with its durable acceptance callback.
	execActionableHold(t, f, e)
	if execs != 1 {
		t.Fatal("valid recording fence did not dispatch once", execs)
	}
}

func TestHoldActionsRefuseWorkflowExitHandler(t *testing.T) {
	for _, phase := range []wf.NodePhase{wf.NodePending, wf.NodeRunning, wf.NodeSucceeded, wf.NodeFailed} {
		t.Run(string(phase), func(t *testing.T) {
			f := liveResume(t)
			f.pods.ExecFunc = actionableTransport(f, 1)
			w := f.config.Workflows.(*fake.Workflows).Object
			w.Status.Nodes["exit-id"] = wf.NodeStatus{ID: "exit-id", Name: w.Name + ".onExit", Phase: phase, Type: wf.NodeTypeSteps}
			e := newTestExecutor(t, f.config)
			rows, err := e.Holds(t.Context(), f.request.Binding)
			compositionOK(t, err)
			checkListedHold(t, rows, argojob.ReasonResumeStart)
			assertHoldActionsRefuse(t, f, e, model.HoldAbandonRemedy)
		})
	}
}

func TestHoldExecAllowsTaskExitHandler(t *testing.T) {
	f := liveResume(t)
	f.pods.ExecFunc = actionableTransport(f, 1)
	w := f.config.Workflows.(*fake.Workflows).Object
	w.Status.Nodes["task-exit"] = wf.NodeStatus{ID: "task-exit", Name: w.Name + ".another.onExit", Phase: wf.NodeSucceeded, Type: wf.NodeTypeSteps}
	execActionableHold(t, f, newTestExecutor(t, f.config))
}
