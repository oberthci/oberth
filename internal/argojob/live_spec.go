package argojob

import (
	"encoding/json"
	"strings"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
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
	path, err := admissioncontract.JSONDifference(want, got, "spec")
	if err != nil {
		return resumeRefusal(ReasonResumeChanged, "spec comparison cannot be decoded")
	}
	if path != "" {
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
