package argojob

import (
	"context"
	"reflect"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/model"
)

func TestRerunFromOffersMatchNativePlanner(t *testing.T) {
	for _, scene := range []string{"siblings", "nested", "loop", "dynamic loop", "hook", "unresolved", "active sibling", "suspended", "outputs", "result", "retry"} {
		t.Run(scene, func(t *testing.T) {
			w, plan, h, want := rerunFromScene(scene)
			before := w.DeepCopy()
			got := new(rerunOffers).steps(t.Context(), w, fromStepInput{plan: plan, hold: h})
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("offers %v, want %v", got, want)
			}
			for _, entry := range plan.Entries {
				_, _, err := planFromStep(t.Context(), w, fromStepInput{plan: plan, hold: h, from: entry.Path})
				if got[entry.Path] != (err == nil) {
					t.Fatalf("%s: offer=%v planner=%v", entry.Path, got, err)
				}
			}
			if !reflect.DeepEqual(w, before) {
				t.Fatal("advice mutated native Workflow")
			}
		})
	}
}

func rerunFromScene(scene string) (*wf.Workflow, admissioncontract.Plan, model.LiveHold, map[string]bool) {
	w, plan, h := upstreamGraph()
	want := map[string]bool{}
	switch scene {
	case "siblings":
		want = map[string]bool{"setup": true, "gen": true, "build": true}
	case "nested", "hook":
		prefix := "nested."
		if scene == "hook" {
			prefix = "onExit."
			w.Spec.OnExit = "pipeline"
		}
		nestRerunGraph(w, &plan, prefix)
		h.Step = prefix + h.Step
		want = map[string]bool{prefix + "setup": true, prefix + "gen": true, prefix + "build": true}
	case "loop":
		// Two native passes of one task; each item is its own plan step.
		renameRerunStep(w, &plan, "gen", "gen(0:a)")
		second := w.Status.Nodes["gen"]
		second.ID, second.Name = "gen-b", "pipeline.gen(1:b)"
		w.Status.Nodes["gen-b"] = second
		setup := w.Status.Nodes["setup"]
		setup.Children = append(setup.Children, "gen-b")
		w.Status.Nodes["setup"] = setup
		entry := plan.Entries[1]
		entry.Path = "gen(1:b)"
		plan.Entries = append(plan.Entries, entry)
		w.Spec.Templates[0].DAG.Tasks[1].WithItems = []wf.Item{{Value: []byte(`"a"`)}, {Value: []byte(`"b"`)}}
		want = map[string]bool{"setup": true, "gen(0:a)": true, "gen(1:b)": true, "build": true}
	case "dynamic loop":
		plan.Entries[1].Dynamic = true
		task := &w.Spec.Templates[0].DAG.Tasks[1]
		task.WithItems = []wf.Item{{Value: []byte(`"a"`)}, {Value: []byte(`"b"`)}}
	case "unresolved":
		plan.Exact = false
	case "active sibling":
		n := w.Status.Nodes["other"]
		n.Phase = wf.NodeRunning
		w.Status.Nodes["other"] = n
	case "suspended":
		w.Spec.Suspend = new(true)
	case "outputs", "result":
		// build's output would survive beside a rerun gen; only later steps stay safe.
		mutateUpstreamEntry(scene, &plan)
		want = map[string]bool{"build": true}
	case "retry":
		w.Spec.Templates = append(w.Spec.Templates, wf.Template{Name: "retried", RetryStrategy: &wf.RetryStrategy{}})
		n := w.Status.Nodes["gen"]
		n.TemplateName = "retried"
		w.Status.Nodes["gen"] = n
		want = map[string]bool{"build": true}
	}
	return w, plan, h, want
}

func nestRerunGraph(w *wf.Workflow, plan *admissioncontract.Plan, prefix string) {
	root := w.Status.Nodes[w.Name]
	root.ID, root.Name, root.BoundaryID = "inner", w.Name+"."+prefix[:len(prefix)-1], w.Name
	w.Status.Nodes[root.ID] = root
	outer := w.Status.Nodes[w.Name]
	outer.Children = []string{"inner"}
	w.Status.Nodes[w.Name] = outer
	for id, n := range w.Status.Nodes {
		if n.Type == wf.NodeTypePod {
			n.Name = w.Name + "." + prefix + id
			n.BoundaryID = "inner"
			w.Status.Nodes[id] = n
		}
	}
	for i := range plan.Entries {
		plan.Entries[i].Path = prefix + plan.Entries[i].Path
	}
}

func renameRerunStep(w *wf.Workflow, plan *admissioncontract.Plan, from, to string) {
	n := w.Status.Nodes[from]
	n.Name = w.Name + "." + to
	w.Status.Nodes[from] = n
	for i := range plan.Entries {
		if plan.Entries[i].Path == from {
			plan.Entries[i].Path = to
		}
	}
}

func TestRerunOffersReplanOnlyForAnotherWorkflowOrHold(t *testing.T) {
	w, plan, h := upstreamGraph()
	offers, in := rerunOffers{}, fromStepInput{plan: plan, hold: h}
	first := offers.steps(t.Context(), w, in)
	if len(first) != 3 {
		t.Fatal(first)
	}
	first["gen"] = false
	other := w.Status.Nodes["other"]
	other.Phase = wf.NodeRunning
	w.Status.Nodes["other"] = other
	if got := offers.steps(t.Context(), w, in); len(got) != 3 || !got["gen"] {
		t.Fatal("the same Workflow version was planned again or shared", got)
	}
	in.hold.Generation++
	if got := offers.steps(t.Context(), w, in); len(got) != 0 {
		t.Fatal("another hold reused old offers", got)
	}
	other.Phase = wf.NodeSucceeded
	w.Status.Nodes["other"] = other
	w.ResourceVersion = "2"
	if got := offers.steps(t.Context(), w, in); len(got) != 3 {
		t.Fatal("another Workflow version reused old offers", got)
	}
}

func TestRerunOffersContinueAnInterruptedScan(t *testing.T) {
	w, plan, h := upstreamGraph()
	in := fromStepInput{plan: plan, hold: h}
	var o rerunOffers
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if got := o.steps(ctx, w, in); got != nil {
		t.Fatal(got)
	}
	// Simulate an observation cut after the first successful plan.
	o.allowed["setup"] = true
	o.next = 1
	o.advance(ctx, w, in)
	if o.next != 1 || len(o.allowed) != 1 {
		t.Fatal("cancelled scan consumed work", o)
	}
	got := o.steps(t.Context(), w, in)
	if o.next != len(plan.Entries) || len(got) != 3 || !got["setup"] || !got["gen"] || !got["build"] {
		t.Fatal("incomplete second observation", o)
	}
}
