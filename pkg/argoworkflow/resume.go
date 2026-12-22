package argoworkflow

import (
	"cmp"
	"encoding/json"
	"slices"

	"github.com/oberthci/oberth/internal/sourcecontract"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
)

// SameExecution permits source/run identity and server placement evidence to move.
// Grants, accounts, pins and all authored execution inputs remain sealed.
func SameExecution(a, b admissioncontract.PreparedView) bool {
	return sameResumeSpec(a.Workflow, b.Workflow) && sameResumePlan(a.Plan, b.Plan) &&
		sameResumeJSON(a.Grants, b.Grants) && sameResumeJSON(a.Identity, b.Identity) &&
		sameResumeJSON(a.Defaults, b.Defaults) && sameResumeJSON(a.Templates, b.Templates) && samePins(a, b)
}

func sameResumeSpec(a, b *wf.Workflow) bool {
	if a == nil || b == nil {
		return false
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
			return false
		}
		w.Spec.PodSpecPatch = patch
	}
	xb, xe := json.Marshal(x.Spec)
	yb, ye := json.Marshal(y.Spec)
	return xe == nil && ye == nil && string(xb) == string(yb) && sameResumeJSON(x.ObjectMeta, y.ObjectMeta)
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

func samePins(a, b admissioncontract.PreparedView) bool {
	x, y := a.Clone(), b.Clone()
	for _, v := range []*admissioncontract.PreparedView{&x, &y} {
		for i := range v.SourceBindings {
			if v.SourceBindings[i].Descriptor.Kind == "main" {
				v.SourceBindings[i] = sourcecontract.Binding{}
			}
		}
	}
	return sameResumeJSON(x.SourceBindings, y.SourceBindings)
}

// ResumeAdmission retains F's checkout and grants under the unchanged native spec.
// Callers must establish SameExecution before requesting this seal.
func ResumeAdmission(fresh *admissioncontract.PreparedAdmission, old admissioncontract.PreparedView) (*admissioncontract.PreparedAdmission, error) {
	v := fresh.View()
	v.Workflow = old.Workflow.DeepCopy()
	return admissioncontract.Seal(v)
}

// Position and parallel borders describe display, not execution authority.
func sameResumePlan(a, b admissioncontract.Plan) bool {
	a.Entries, b.Entries = slices.Clone(a.Entries), slices.Clone(b.Entries)
	for _, plan := range []*admissioncontract.Plan{&a, &b} {
		for i := range plan.Entries {
			plan.Entries[i].ParallelGroup = 0
		}
		slices.SortFunc(plan.Entries, func(x, y admissioncontract.PlanEntry) int { return cmp.Compare(x.Path, y.Path) })
	}
	return sameResumeJSON(a, b)
}

func sameResumeJSON(a, b any) bool {
	x, xe := json.Marshal(a)
	y, ye := json.Marshal(b)
	return xe == nil && ye == nil && string(x) == string(y)
}
