package argoworkflow

import (
	"cmp"
	"encoding/json"
	"slices"

	"github.com/oberthci/oberth/internal/sourcecontract"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
)

// ExecutionDifference names an execution input that prevents resuming. Source
// identity, server placement and generated helper images may move at admission;
// ResumeAdmission retains the predecessor's exact native execution.
func ExecutionDifference(a, b admissioncontract.PreparedView) string {
	if path := resumeSpecDifference(a.Workflow, b.Workflow); path != "" {
		return path
	}
	for _, field := range []struct {
		a, b any
		path string
	}{
		{resumePlan(a.Plan), resumePlan(b.Plan), "plan"},
		{a.Grants, b.Grants, "grants"}, {a.Identity, b.Identity, "identity"},
		{a.Defaults, b.Defaults, "defaults"}, {a.Templates, b.Templates, "templates"},
		{resumePins(a), resumePins(b), "source_bindings"},
	} {
		if path := resumeDifference(field.a, field.b, field.path); path != "" {
			return path
		}
	}
	return ""
}

func resumeSpecDifference(a, b *wf.Workflow) string {
	if a == nil || b == nil {
		return "spec"
	}
	x, y := a.DeepCopy(), b.DeepCopy()
	for _, w := range []*wf.Workflow{x, y} {
		for i := range w.Spec.Arguments.Parameters {
			if w.Spec.Arguments.Parameters[i].Name == "oberth-source" {
				w.Spec.Arguments.Parameters[i].Value = nil
			}
		}
		patch, err := resumePodSpecPatch(w.Spec.PodSpecPatch)
		if err != nil {
			return "spec.podSpecPatch"
		}
		w.Spec.PodSpecPatch = patch
		for i := range w.Spec.Templates {
			resumeHelperImages(&w.Spec.Templates[i])
		}
	}
	if path := resumeDifference(x.Spec, y.Spec, "spec"); path != "" {
		return path
	}
	return resumeDifference(x.ObjectMeta, y.ObjectMeta, "metadata")
}

// Admission reserves these init names; authored containers cannot impersonate
// them. Compare every other helper field, including presence, command and mounts.
func resumeHelperImages(t *wf.Template) {
	for i := range t.InitContainers {
		c := &t.InitContainers[i]
		switch c.Name {
		case "oberth-hold-install", "oberth-pod-evidence", "oberth-secret-install":
			c.Image = ""
		}
	}
	for i := range t.Steps {
		for j := range t.Steps[i].Steps {
			if child := t.Steps[i].Steps[j].Inline; child != nil {
				resumeHelperImages(child)
			}
		}
	}
	if t.DAG != nil {
		for i := range t.DAG.Tasks {
			if child := t.DAG.Tasks[i].Inline; child != nil {
				resumeHelperImages(child)
			}
		}
	}
}

// Authored podSpecPatch is refused. Only affinity carries live placement
// evidence; retain every other delivery input when comparing copied specs.
func resumePodSpecPatch(text string) (string, error) {
	if text == "" {
		return "", nil
	}
	var patch map[string]json.RawMessage
	if err := json.Unmarshal([]byte(text), &patch); err != nil {
		return "", err
	}
	delete(patch, "affinity")
	if len(patch) == 0 {
		return "", nil
	}
	raw, err := json.Marshal(patch)
	return string(raw), err
}

func resumePins(v admissioncontract.PreparedView) []sourcecontract.Binding {
	pins := slices.Clone(v.SourceBindings)
	for i := range pins {
		if pins[i].Descriptor.Kind == "main" {
			pins[i] = sourcecontract.Binding{}
		}
	}
	return pins
}

// ResumeAdmission retains F's checkout and grants under the unchanged native spec.
// Callers must establish ExecutionDifference is empty before requesting this seal.
func ResumeAdmission(fresh *admissioncontract.PreparedAdmission, old admissioncontract.PreparedView) (*admissioncontract.PreparedAdmission, error) {
	v := fresh.View()
	v.Workflow = old.Workflow.DeepCopy()
	return admissioncontract.Seal(v)
}

// Position and parallel borders describe display, not execution authority.
func resumePlan(p admissioncontract.Plan) admissioncontract.Plan {
	p.Entries = slices.Clone(p.Entries)
	for i := range p.Entries {
		p.Entries[i].ParallelGroup = 0
	}
	slices.SortFunc(p.Entries, func(x, y admissioncontract.PlanEntry) int { return cmp.Compare(x.Path, y.Path) })
	return p
}

func resumeDifference(a, b any, path string) string {
	x, xe := json.Marshal(a)
	y, ye := json.Marshal(b)
	if xe != nil || ye != nil {
		return path
	}
	difference, err := admissioncontract.JSONDifference(x, y, path)
	if err != nil {
		return path
	}
	return difference
}
