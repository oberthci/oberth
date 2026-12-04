package argoworkflow

import (
	"encoding/json"
	"regexp"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
)

func holdHasOutputs(t *wf.Template) bool {
	return len(t.Outputs.Parameters) > 0 || len(t.Outputs.Artifacts) > 0
}

// Match dot and quoted bracket selectors in both jsonPath and jqFilter.
var holdSecretField = regexp.MustCompile(`(?:\.\s*['"]?|\[\s*['"])(?:data|stringData)\b`)

func holdResourceSecret(t *wf.Template) bool {
	if t.Resource == nil {
		return false
	}
	outputs, secretField := holdResourceOutputs(t)
	if !outputs {
		return false
	}
	// This only classifies output provenance. Admission still enforces the
	// resource envelope, action, namespace, kind allow-list and exact grants.
	raw, err := oneDocument([]byte(t.Resource.Manifest))
	var object map[string]any
	if err != nil || json.Unmarshal(raw, &object) != nil {
		return true
	}
	kind := ResourceKind{APIVersion: stringField(object, "apiVersion"), Kind: stringField(object, "kind"), Actions: []string{"get"}}
	if !validResourceKind(kind) {
		return true // Missing, templated or unparseable kind/apiVersion.
	}
	// Every action on a Secret with outputs is conservative, including get,
	// patch, apply, create and replace; admission's action set stays unchanged.
	return kind.Kind == "Secret" || secretField
}

func holdResourceOutputs(t *wf.Template) (outputs, secretField bool) {
	outputs = len(t.Outputs.Artifacts) > 0
	for _, p := range t.Outputs.Parameters {
		if v := p.ValueFrom; v != nil && (v.JSONPath != "" || v.JQFilter != "") {
			outputs = true
			secretField = secretField || holdSecretField.MatchString(v.JSONPath) || holdSecretField.MatchString(v.JQFilter)
		}
	}
	return outputs, secretField
}
