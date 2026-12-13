package argoworkflow

import (
	"slices"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
)

func TestPlanLevelsCrossNestedDAGAndSteps(t *testing.T) {
	for _, stepsRoot := range []bool{false, true} {
		t.Run(map[bool]string{false: "steps-in-DAG", true: "DAG-in-steps"}[stepsRoot], func(t *testing.T) {
			w := planDAG()
			root := &w.Spec.Templates[0]
			root.DAG.Tasks = []wf.DAGTask{{Name: "nested", Template: "nested"}, {Name: "peer", Template: "leaf"}, {Name: "finish", Template: "leaf", Dependencies: []string{"nested", "peer"}}}
			nested := wf.Template{Name: "nested", Steps: []wf.ParallelSteps{
				{Steps: []wf.WorkflowStep{{Name: "a", Template: "leaf"}}},
				{Steps: []wf.WorkflowStep{{Name: "b", Template: "leaf"}}},
			}}
			want := []string{"nested[0].a", "peer", "nested[1].b", "finish"}
			if stepsRoot {
				root.DAG = nil
				root.Steps = []wf.ParallelSteps{{Steps: []wf.WorkflowStep{{Name: "nested", Template: "nested"}, {Name: "peer", Template: "leaf"}}}, {Steps: []wf.WorkflowStep{{Name: "finish", Template: "leaf"}}}}
				nested.Steps = nil
				nested.DAG = &wf.DAGTemplate{Tasks: []wf.DAGTask{{Name: "b", Template: "leaf", Dependencies: []string{"a"}}, {Name: "a", Template: "leaf"}}}
				want = []string{"[0].nested.a", "[0].peer", "[0].nested.b", "[1].finish"}
			}
			w.Spec.Templates = append(w.Spec.Templates, nested)
			p, err := planFixture(t.Context(), w, admissionFixture{})
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(planPaths(p), want) {
				t.Fatalf("got %q want %q", planPaths(p), want)
			}
			if p.Entries[0].ParallelGroup == 0 || p.Entries[0].ParallelGroup != p.Entries[1].ParallelGroup || p.Entries[2].ParallelGroup != 0 || p.Entries[3].ParallelGroup != 0 {
				t.Fatal(p)
			}
		})
	}
}

func TestPlanNestedLoopHooksAndSerialLevels(t *testing.T) {
	w := planDAG()
	w.Spec.OnExit = "leaf"
	w.Spec.Templates[0].DAG.Tasks = []wf.DAGTask{
		{Name: "nested", Template: "nested", OnExit: "leaf", WithItems: loopItems()},
		{Name: "peer", Template: "leaf"},
		{Name: "finish", Template: "leaf", Dependencies: []string{"nested"}},
	}
	w.Spec.Templates = append(w.Spec.Templates, wf.Template{Name: "nested", Steps: []wf.ParallelSteps{
		{Steps: []wf.WorkflowStep{{Name: "a", Template: "leaf"}}},
		{Steps: []wf.WorkflowStep{{Name: "b", Template: "leaf"}}},
	}})
	p, err := planFixture(t.Context(), w, admissionFixture{})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"nested(0:a)[0].a", "nested(1:b)[0].a", "peer", "nested(0:a)[1].b", "nested(0:a).onExit", "nested(1:b)[1].b", "nested(1:b).onExit", "nested.onExit", "finish", "onExit"}
	if !slices.Equal(planPaths(p), want) {
		t.Fatalf("got %q want %q", planPaths(p), want)
	}
	for _, e := range p.Entries {
		if e.Name == "onExit" && e.ParallelGroup != 0 {
			t.Fatal("hook grouped", e)
		}
	}
	one := int64(1)
	w.Spec.Templates[2].Parallelism = &one
	p, err = planFixture(t.Context(), w, admissionFixture{})
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range p.Entries {
		if e.ParallelGroup != 0 {
			t.Fatal("serial descendant grouped", e)
		}
	}
}

func TestPlanDependenciesWaitForExitHookLevels(t *testing.T) {
	w := planDAG()
	w.Spec.Templates[0].DAG.Tasks = []wf.DAGTask{
		{Name: "a", Template: "leaf", OnExit: "leaf"},
		{Name: "peer", Template: "nested"},
		{Name: "b", Template: "leaf", Dependencies: []string{"a"}},
	}
	w.Spec.Templates = append(w.Spec.Templates, wf.Template{Name: "nested", Steps: []wf.ParallelSteps{
		{Steps: []wf.WorkflowStep{{Name: "x", Template: "leaf"}}}, {Steps: []wf.WorkflowStep{{Name: "y", Template: "leaf"}}},
	}})
	p, err := planFixture(t.Context(), w, admissionFixture{})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"a", "a.onExit", "peer[0].x", "peer[1].y", "b"}
	if !slices.Equal(planPaths(p), want) {
		t.Fatalf("got %q want %q", planPaths(p), want)
	}
	if p.Entries[3].ParallelGroup != 0 || p.Entries[4].ParallelGroup != 0 {
		t.Fatal("dependent grouped before exit hook finishes", p)
	}
}

func TestWorkflowExitHandlerFollowsLifecycleHooks(t *testing.T) {
	w := planDAG()
	w.Spec.OnExit = "leaf"
	w.Spec.Hooks = wf.LifecycleHooks{"running": {Template: "leaf", Expression: "workflow.status == 'Running'"}}
	p, err := planFixture(t.Context(), w, admissionFixture{})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"run", "hooks.running", "onExit"}; !slices.Equal(planPaths(p), want) {
		t.Fatalf("workflow exit is not last: got %q want %q", planPaths(p), want)
	}
}

func TestPlanLevelTiesKeepDeclarationOrder(t *testing.T) {
	w := planDAG()
	w.Spec.Templates[0].DAG.Tasks = []wf.DAGTask{{Name: "after-a", Template: "leaf", Dependencies: []string{"a"}}, {Name: "a", Template: "leaf"}, {Name: "nested", Template: "nested"}}
	w.Spec.OnExit = "leaf"
	w.Spec.Templates = append(w.Spec.Templates, wf.Template{Name: "nested", Steps: []wf.ParallelSteps{
		{Steps: []wf.WorkflowStep{{Name: "first", Template: "leaf"}}}, {Steps: []wf.WorkflowStep{{Name: "second", Template: "leaf"}}},
	}})
	p, err := planFixture(t.Context(), w, admissionFixture{})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"a", "nested[0].first", "after-a", "nested[1].second", "onExit"}; !slices.Equal(planPaths(p), want) {
		t.Fatalf("got %q want %q", planPaths(p), want)
	}
}
