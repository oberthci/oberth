package argoworkflow

import (
	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/pkg/argoworkflow/defaults"
)

// EffectiveTemplates expands the local declarations of a validated document.
// Read the authored file so inspection identities and issued values stay out.
func EffectiveTemplates(document []byte) ([]wf.Template, error) {
	w, err := Decode(document)
	if err != nil {
		return nil, err
	}
	for i := range w.Spec.Templates {
		t, err := defaults.Template(w.Spec.TemplateDefaults, &w.Spec.Templates[i])
		if err != nil {
			return nil, err
		}
		w.Spec.Templates[i] = *t
	}
	return w.Spec.Templates, nil
}
