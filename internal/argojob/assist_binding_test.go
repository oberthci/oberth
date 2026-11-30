package argojob

import (
	"encoding/json"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestAssistPersistedSourceBinding(t *testing.T) {
	for _, shape := range []string{"root", "named", "inline-dag", "inline-steps", "nested-inline"} {
		t.Run(shape, func(t *testing.T) {
			checkPersistedSourceBinding(t, shape)
		})
	}
}

func checkPersistedSourceBinding(t *testing.T, shape string) {
	t.Helper()
	w, h, key := patchBindingWorkflow(shape)
	view := admissioncontract.PreparedView{Workflow: w, Plan: admissioncontract.Plan{Entries: []admissioncontract.PlanEntry{{Path: h.Step, Name: "unrelated-display", Template: key}}}, SourceBindings: []sourcecontract.Binding{{Template: key, Descriptor: sourcecontract.Descriptor{Kind: sourcecontract.Main}}}}
	raw, err := json.Marshal(view)
	if err != nil {
		t.Fatal(err)
	}
	var r stateport.Run
	if err = json.Unmarshal(raw, &r.Admission); err != nil {
		t.Fatal(err)
	}
	if r.Admission.Plan.Entries[0].Template != "" {
		t.Fatal("fixture retained private plan evidence")
	}
	if !heldHasMain(r, w, h) {
		t.Fatal("persisted main-source binding skipped capture")
	}
	r.Admission.SourceBindings[0].Descriptor.Kind = sourcecontract.Pinned
	if heldHasMain(r, w, h) {
		t.Fatal("pinned source entered main-source capture")
	}
	r.Admission.SourceBindings[0].Descriptor.Kind = sourcecontract.Main
	r.Admission.SourceBindings[0].Template = "unrelated-display"
	if heldHasMain(r, w, h) {
		t.Fatal("display name established source identity")
	}
	r.Admission.SourceBindings[0].Template = key
	n := w.Status.Nodes[h.NodeID]
	n.TemplateRef = &wf.TemplateRef{Name: "foreign", Template: "leaf"}
	w.Status.Nodes[h.NodeID] = n
	if heldHasMain(r, w, h) {
		t.Fatal("foreign template established local source identity")
	}
	h.NodeID = "other"
	if heldHasMain(r, w, h) {
		t.Fatal("another template's main source entered capture")
	}
}

func patchBindingWorkflow(shape string) (*wf.Workflow, model.LiveHold, string) {
	leaf := wf.Template{Name: "leaf"}
	group := wf.Template{Name: "group"}
	key, step := "leaf", "alias"
	node := wf.NodeStatus{ID: "held", Name: "workflow.alias", TemplateName: "leaf"}
	switch shape {
	case "root":
		step, node.Name = "", "workflow"
	case "inline-dag", "nested-inline":
		group.DAG = &wf.DAGTemplate{Tasks: []wf.DAGTask{{Name: "alias", Inline: &leaf}}}
		key = `spec.templates["group"].dag.tasks[alias]`
		node.TemplateName, node.BoundaryID = "", "parent"
		if shape == "nested-inline" {
			nested := group
			group.DAG = &wf.DAGTemplate{Tasks: []wf.DAGTask{{Name: "nested", Inline: &nested}}}
			key = `spec.templates["group"].dag.tasks[nested].inline.dag.tasks[alias]`
			step, node.Name, node.BoundaryID = "nested.alias", "workflow.nested.alias", "nested"
		}
	case "inline-steps":
		group.Steps = []wf.ParallelSteps{{Steps: []wf.WorkflowStep{{Name: "alias", Inline: &leaf}}}}
		key = `spec.templates["group"].steps[0]["alias"]`
		step, node.Name, node.TemplateName, node.BoundaryID = "[0].alias", "workflow[0].alias", "", "parent"
	}
	w := &wf.Workflow{Spec: wf.WorkflowSpec{Templates: []wf.Template{group, leaf, {Name: "other"}}}, Status: wf.WorkflowStatus{Nodes: wf.Nodes{
		"held": node, "parent": {ID: "parent", Name: "workflow", TemplateName: "group"},
		"nested": {ID: "nested", Name: "workflow.nested", BoundaryID: "parent"},
		"other":  {ID: "other", TemplateName: "other"},
	}}}
	return w, model.LiveHold{HeldNotice: model.HeldNotice{NodeID: "held", Step: step}}, key
}
