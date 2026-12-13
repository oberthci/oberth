package argojob

import (
	"reflect"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/model"
)

func TestRerunFromOffersMatchNativePlanner(t *testing.T) {
	for _, scene := range []string{"siblings", "nested", "loop", "hook", "unresolved", "active sibling", "suspended"} {
		t.Run(scene, func(t *testing.T) {
			w, plan, h, want := rerunFromScene(scene)
			before := w.DeepCopy()
			got := rerunFromSteps(t.Context(), w, plan, h)
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("offers %v, want %v", got, want)
			}
			for _, entry := range plan.Entries {
				_, err := fromStepSelection(w, fromStepInput{plan: plan, hold: h, from: entry.Path})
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
