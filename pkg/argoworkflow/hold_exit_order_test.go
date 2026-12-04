package argoworkflow

import (
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	core "k8s.io/api/core/v1"
)

func exitClaimOrder(t *testing.T, w *wf.Workflow) (*graph, *holdVolumeOrdering) {
	t.Helper()
	g := newGraph(t.Context(), w, requestFor(t, w), Policy{})
	g.build()
	return g, g.holdVolumeOrder()
}

func TestHoldExitClaimEligibility(t *testing.T) {
	for _, tc := range []struct {
		file            string
		eligible, total int
	}{
		{"exit-router-claim", 3, 4},
		{"exit-router-merged-claim", 3, 5},
		{"neg-exit-router-kept-claim", 0, 4},
		{"neg-task-exit-hook-relay", 1, 3},
	} {
		t.Run(tc.file, func(t *testing.T) {
			w := holdChannelWorkflow(t, tc.file)
			plan := holdPlanFor(t, w, requestFor(t, w), Policy{})
			eligible := 0
			for _, e := range plan.Entries {
				if e.HoldEligible {
					eligible++
				}
				t.Logf("%s: eligible=%t reason=%q", e.Path, e.HoldEligible, e.HoldRefusal)
			}
			if eligible != tc.eligible || len(plan.Entries) != tc.total {
				t.Fatalf("got %d/%d eligible, want %d/%d", eligible, len(plan.Entries), tc.eligible, tc.total)
			}
		})
	}
}

func TestHoldExitOrderingRequiresFreshClaims(t *testing.T) {
	for _, shape := range []string{"fresh", "kept", "success GC", "no claims", "exit hook", "running hook"} {
		t.Run(shape, func(t *testing.T) {
			w := holdChannelWorkflow(t, "exit-router-claim")
			switch shape {
			case "kept":
				w.Spec.VolumeClaimGC = nil
			case "success GC":
				w.Spec.VolumeClaimGC.Strategy = wf.VolumeClaimGCOnSuccess
			case "no claims":
				w.Spec.VolumeClaimTemplates = nil
			case "exit hook":
				w.Spec.OnExit, w.Spec.Hooks = "", wf.LifecycleHooks{wf.ExitLifecycleEvent: {Template: "exit-router"}}
			case "running hook":
				w.Spec.OnExit, w.Spec.Hooks = "", wf.LifecycleHooks{"running": {Template: "exit-router", Expression: "workflow.status == 'Running'"}}
			}
			g, order := exitClaimOrder(t, w)
			want := shape == "fresh" || shape == "exit hook"
			for _, source := range []string{"unit", "unit-b", "unit-c"} {
				if got := order.before(g.byKey[source], g.byKey["verdict"]); got != want {
					t.Fatalf("%s before verdict = %t, want %t", source, got, want)
				}
			}
		})
	}
}

func TestHoldTaskExitOrdering(t *testing.T) {
	for _, shape := range []string{"plain", "fanout", "retrying parent", "uncertain owner", "live source", "repeated hook"} {
		t.Run(shape, func(t *testing.T) {
			w := holdChannelWorkflow(t, "neg-task-exit-hook-relay")
			// A predecessor outside the hooked call also finishes before its hook.
			pre := *w.Spec.Templates[1].DeepCopy()
			pre.Name = "pre"
			w.Spec.Templates = append(w.Spec.Templates, pre)
			main := &w.Spec.Templates[0]
			main.DAG.Tasks[0].Dependencies = []string{"pre"}
			main.DAG.Tasks = append(main.DAG.Tasks, wf.DAGTask{Name: "pre", Template: "pre"})
			switch shape {
			case "fanout":
				main.DAG.Tasks[0].WithParam = "[1,2]"
			case "retrying parent":
				main.RetryStrategy = &wf.RetryStrategy{}
			case "uncertain owner":
				w.Spec.Templates[1].Sidecars = []wf.UserContainer{{Container: core.Container{Name: "companion"}}}
			case "live source":
				w.Spec.Templates[len(w.Spec.Templates)-1].Sidecars = []wf.UserContainer{{Container: core.Container{Name: "companion"}}}
			case "repeated hook":
				w.Spec.Templates = append(w.Spec.Templates, wf.Template{Name: "hook", Steps: []wf.ParallelSteps{{Steps: []wf.WorkflowStep{{Name: "write", Template: "verdict", WithParam: "[1,2]"}}}}})
				main.DAG.Tasks[0].Hooks[wf.ExitLifecycleEvent] = wf.LifecycleHook{Template: "hook"}
			}
			g, order := exitClaimOrder(t, w)
			if got := order.before(g.byKey["unit"], g.byKey["verdict"]); got != (shape == "plain" || shape == "live source") {
				t.Fatal("hook owner completion ordering changed", got, shape)
			}
			if got := order.before(g.byKey["pre"], g.byKey["verdict"]); got != (shape == "plain") {
				t.Fatal("hook predecessor ordering changed", got, shape)
			}
			if order.before(g.byKey["reader"], g.byKey["verdict"]) || order.before(g.byKey["verdict"], g.byKey["reader"]) {
				t.Fatal("hook divergence established ordinary task ordering")
			}
		})
	}
}

func TestHoldFreshFailureContinuationOrdering(t *testing.T) {
	for _, fresh := range []bool{false, true} {
		w := holdChannelWorkflow(t, "exit-router-claim")
		w.Spec.Templates[0].DAG.Tasks[0].ContinueOn = &wf.ContinueOn{Failed: true}
		if !fresh {
			w.Spec.VolumeClaimGC = nil
		}
		g, order := exitClaimOrder(t, w)
		if got := order.before(g.byKey["unit"], g.byKey["unit-b"]); got != fresh {
			t.Fatal("failure continuation ordering disagrees with claim lifetime", fresh, got)
		}
	}
}

func TestHoldVolumeInvocationsMustAllPrecedeWriter(t *testing.T) {
	w := holdChannelWorkflow(t, "exit-router-merged-claim")
	g, order := exitClaimOrder(t, w)
	if len(order.invocations[g.byKey["fence"]]) != 2 || !order.before(g.byKey["unit"], g.byKey["fence"]) {
		t.Fatal("distinct fence invocations lost their routes")
	}
	// Reuse a main template after the writer: its earlier call must share
	// the refusal, because both invocations get the same native wrapper.
	last := &w.Spec.Templates[5]
	last.Steps = append(last.Steps, wf.ParallelSteps{Steps: []wf.WorkflowStep{{Name: "again", Template: "unit"}}})
	g, order = exitClaimOrder(t, w)
	if order.before(g.byKey["unit"], g.byKey["fence"]) {
		t.Fatal("one early invocation certified a later reader")
	}
	checkChannelRefusal(t, w, "first", "input origin unknown")
	checkChannelRefusal(t, w, "again", "input origin unknown")
}

func TestHoldExitHookStepDivergence(t *testing.T) {
	w := holdChannelWorkflow(t, "neg-task-exit-hook-relay")
	main := &w.Spec.Templates[0]
	main.Steps = []wf.ParallelSteps{
		{Steps: []wf.WorkflowStep{{Name: "first", Template: "unit", Hooks: main.DAG.Tasks[0].Hooks}}},
		{Steps: []wf.WorkflowStep{{Name: "reader", Template: "reader"}}},
	}
	main.DAG = nil
	g, order := exitClaimOrder(t, w)
	if !order.before(g.byKey["unit"], g.byKey["verdict"]) {
		t.Fatal("step exit hook lost its owner ordering")
	}
	if order.before(g.byKey["verdict"], g.byKey["reader"]) {
		t.Fatal("hook's default step group established order with a real step")
	}
}

func TestHoldExitRepeatedGroupInvocations(t *testing.T) {
	w := holdChannelWorkflow(t, "exit-router-claim")
	router := &w.Spec.Templates[4]
	router.Steps = append(router.Steps, wf.ParallelSteps{Steps: []wf.WorkflowStep{{Name: "finish-again", Template: "finish"}}})
	g, order := exitClaimOrder(t, w)
	if len(order.invocations[g.byKey["unit-c"]]) != 2 || len(order.invocations[g.byKey["verdict"]]) != 2 {
		t.Fatal("nested call sites merged across group invocations")
	}
	if !order.before(g.byKey["unit"], g.byKey["verdict"]) || order.before(g.byKey["unit-c"], g.byKey["verdict"]) {
		t.Fatal("nested invocation routes lost the intervening writer")
	}
	checkChannelRefusal(t, w, "first", "")
	checkChannelRefusal(t, w, "probe", "input origin unknown")
}

func TestHoldVolumeInvocationTraversalBound(t *testing.T) {
	for _, cyclic := range []bool{false, true} {
		t.Run(map[bool]string{false: "expanding", true: "cyclic"}[cyclic], func(t *testing.T) {
			w := holdChannelWorkflow(t, "exit-router-claim")
			g, _ := exitClaimOrder(t, w)
			next := g.byKey["unit"]
			if cyclic {
				next.calls = []*call{{target: next}}
			} else {
				for range 17 {
					n := &node{template: &wf.Template{}, calls: []*call{{target: next}, {target: next}}}
					g.nodes = append(g.nodes, n)
					next = n
				}
			}
			g.roots[0].target = next
			order := g.holdVolumeOrder()
			if !order.exhausted || order.before(g.byKey["unit"], g.byKey["verdict"]) {
				t.Fatal("incomplete invocation traversal established ordering")
			}
			for _, n := range g.nodes {
				if !order.reachable[n] {
					t.Fatal("incomplete traversal hid a possible writer")
				}
			}
		})
	}
}

func TestHoldTaskExitTreeInheritsOwnerUncertainty(t *testing.T) {
	for _, fanout := range []bool{false, true} {
		w := holdChannelWorkflow(t, "exit-router-claim")
		w.Spec.OnExit = ""
		first := &w.Spec.Templates[0].DAG.Tasks[0]
		first.Hooks = wf.LifecycleHooks{wf.ExitLifecycleEvent: {Template: "exit-router"}}
		if fanout {
			first.WithParam = "[1,2]"
		}
		g, order := exitClaimOrder(t, w)
		if got := order.before(g.byKey["unit-c"], g.byKey["verdict"]); got == fanout {
			t.Fatal("task exit tree did not inherit owner uncertainty", fanout, got)
		}
	}
}

func TestHoldExitSourceMustEnd(t *testing.T) {
	for _, shape := range []string{"sidecar", "daemon", "restartable init", "container set"} {
		t.Run(shape, func(t *testing.T) {
			w := holdChannelWorkflow(t, "exit-router-claim")
			source := &w.Spec.Templates[1]
			switch shape {
			case "sidecar":
				source.Sidecars = []wf.UserContainer{{Container: core.Container{Name: "companion"}}}
			case "daemon":
				source.Daemon = new(true)
			case "restartable init":
				source.InitContainers = []wf.UserContainer{{Container: core.Container{Name: "init", RestartPolicy: new(core.ContainerRestartPolicyAlways)}}}
			case "container set":
				source.Container, source.ContainerSet = nil, &wf.ContainerSetTemplate{Containers: []wf.ContainerNode{{Container: core.Container{Name: "main"}}, {Container: core.Container{Name: "companion"}}}}
			}
			g, order := exitClaimOrder(t, w)
			if order.before(g.byKey["unit"], g.byKey["verdict"]) {
				t.Fatal("workflow exit ordering allowed a source that can outlive its node")
			}
		})
	}
}

func TestHoldTaskExitOwnerMustBeCertain(t *testing.T) {
	w := holdChannelWorkflow(t, "neg-task-exit-hook-relay")
	w.Spec.Entrypoint = "reader"
	w.Spec.Hooks = wf.LifecycleHooks{"running": {Template: "main", Expression: "workflow.status == 'Running'"}}
	g, order := exitClaimOrder(t, w)
	if order.before(g.byKey["unit"], g.byKey["verdict"]) {
		t.Fatal("task exit ordering escaped its uncertain lifecycle-hook owner")
	}
}
