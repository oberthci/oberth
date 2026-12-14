package stateport

import "github.com/oberthci/oberth/internal/admissioncontract"

// StepNames uses the sealed plan or its durable step projection on list reads.
func (r Run) StepNames() admissioncontract.Plan {
	if len(r.Admission.Plan.Entries) > 0 {
		return r.Admission.Plan
	}
	p := admissioncontract.Plan{}
	for _, step := range r.Steps {
		p.Entries = append(p.Entries, admissioncontract.PlanEntry{Path: step.Path, Name: step.Name})
	}
	return p
}
