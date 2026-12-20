package argojob

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
)

// sameLiveSpec is P5: compare the entire sealed spec, including collection's
// PodGC and TTL policy. Argo's substituteGlobalVariables persists substitutions
// outside spec.templates (notably templateDefaults). Accept exact parameter tags
// resolved with sealed values, never live arguments, outputs or expressions.
func sameLiveSpec(sealed, live *wf.Workflow) error {
	if sealed == nil {
		return resumeRefusal(ReasonResumeChanged, "sealed Workflow is missing")
	}
	live = withoutHoldPause(sealed, live)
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
	want, err = resolvedSealedSpec(expected.Spec)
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

func resolvedSealedSpec(spec wf.WorkflowSpec) ([]byte, error) {
	// Only reproduce sealed parameter substitutions outside spec.templates.
	// Other globals and expressions remain literal and differences fail closed.
	templates := spec.Templates
	spec.Templates = nil
	raw, err := json.Marshal(spec)
	if err != nil {
		return nil, err
	}
	var replacements []string
	for _, p := range spec.Arguments.Parameters {
		if p.Value != nil {
			quoted, err := json.Marshal(p.Value.String())
			if err != nil {
				return nil, err
			}
			replacements = append(replacements, "{{workflow.parameters."+p.Name+"}}", string(quoted[1:len(quoted)-1]))
		}
	}
	// Replacer makes one literal pass: values cannot inject JSON or expand tags.
	resolved := strings.NewReplacer(replacements...).Replace(string(raw))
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

// withoutHoldPause undoes the observer's own writes before a spec comparison:
// the hold pause and the stop that ended a held run do not change the sealed run.
func withoutHoldPause(sealed, live *wf.Workflow) *wf.Workflow {
	paused, ended := pausedOnlyByHold(live), heldRunEnd(live) != ""
	if !paused && !ended {
		return live
	}
	live = live.DeepCopy()
	if paused {
		live.Spec.Suspend = sealed.Spec.Suspend
	}
	if ended {
		restoreCleanupTarget(sealed, live)
		live.Spec.Shutdown = sealed.Spec.Shutdown
		live.Spec.Suspend = sealed.Spec.Suspend
	}
	return live
}

// pausedOnlyByHold reports a suspend that only the hold pause owns.
func pausedOnlyByHold(w *wf.Workflow) bool {
	return w.Annotations[holdPauseAnnotation] != "" && w.Annotations[upstreamRetryAnnotation] == ""
}
