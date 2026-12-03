package argojob

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/argoproj/argo-workflows/v4/util/template"
)

// sameLiveSpec is P5: compare the entire sealed spec, including collection's
// PodGC and TTL policy. Argo's substituteGlobalVariables persists substitutions
// outside spec.templates (notably templateDefaults). Accept that deterministic
// form too, using only sealed argument values, never live arguments or outputs.
func sameLiveSpec(ctx context.Context, sealed, live *wf.Workflow) error {
	if sealed == nil {
		return resumeRefusal(ReasonResumeChanged, "sealed Workflow is missing")
	}
	expected := sealed.DeepCopy()
	prepareCollection(expected)
	want, err := json.Marshal(expected.Spec)
	if err != nil {
		return resumeRefusal(ReasonResumeChanged, "sealed spec cannot be encoded")
	}
	got, err := json.Marshal(live.Spec)
	if err != nil {
		return resumeRefusal(ReasonResumeChanged, "live spec cannot be encoded")
	}
	if string(want) == string(got) {
		return nil
	}
	want, err = resolvedSealedSpec(ctx, expected.Spec)
	if err != nil {
		return resumeRefusal(ReasonResumeChanged, "sealed spec parameters cannot be resolved")
	}
	var a, b any
	for _, input := range []struct {
		raw []byte
		out *any
	}{{want, &a}, {got, &b}} {
		decoder := json.NewDecoder(strings.NewReader(string(input.raw)))
		decoder.UseNumber()
		if err := decoder.Decode(input.out); err != nil {
			return resumeRefusal(ReasonResumeChanged, "spec comparison cannot be decoded")
		}
	}
	if path := specDifference(a, b, "spec"); path != "" {
		// Report a deterministic field path without exposing parameter values.
		return resumeRefusal(ReasonResumeChanged, "live spec differs: "+path)
	}
	return nil
}

func resolvedSealedSpec(ctx context.Context, spec wf.WorkflowSpec) ([]byte, error) {
	// Match the native controller's scope exactly: templates retain expressions.
	templates := spec.Templates
	spec.Templates = nil
	raw, err := json.Marshal(spec)
	if err != nil {
		return nil, err
	}
	params := map[string]any{}
	for _, p := range spec.Arguments.Parameters {
		if p.Value != nil {
			params["workflow.parameters."+p.Name] = p.Value.String()
		}
	}
	resolved, err := template.Replace(ctx, string(raw), params, true)
	if err != nil {
		return nil, err
	}
	var normalized wf.WorkflowSpec
	if err = json.Unmarshal([]byte(resolved), &normalized); err != nil {
		return nil, err
	}
	normalized.Templates = templates
	return json.Marshal(normalized)
}

func specDifference(want, got any, path string) string {
	switch a := want.(type) {
	case map[string]any:
		b, ok := got.(map[string]any)
		if !ok {
			return path
		}
		return specMapDifference(a, b, path)
	case []any:
		b, ok := got.([]any)
		if !ok {
			return path
		}
		return specListDifference(a, b, path)
	default:
		if want != got {
			return path
		}
	}
	return ""
}

func specMapDifference(want, got map[string]any, path string) string {
	keys := maps.Clone(want)
	maps.Copy(keys, got)
	for _, key := range slices.Sorted(maps.Keys(keys)) {
		av, aok := want[key]
		bv, bok := got[key]
		field := path + "." + key
		if aok != bok {
			return field
		}
		if diff := specDifference(av, bv, field); diff != "" {
			return diff
		}
	}
	return ""
}

func specListDifference(want, got []any, path string) string {
	for i := 0; i < max(len(want), len(got)); i++ {
		field := fmt.Sprintf("%s[%d]", path, i)
		if i >= len(want) || i >= len(got) {
			return field
		}
		if diff := specDifference(want[i], got[i], field); diff != "" {
			return diff
		}
	}
	return ""
}
