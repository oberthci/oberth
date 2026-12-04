package argoworkflow

import (
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	core "k8s.io/api/core/v1"
)

func TestHoldResultReferencesExcludeLiteralText(t *testing.T) {
	t.Parallel()
	for _, text := range []string{"echo outputs.result", "tasks.producer.outputs.result", "outputs['result']", "literal outputs.result and {{workflow.parameters.oberth-trigger}}"} {
		w := simpleWorkflow()
		w.Spec.Templates[0].Container.Args = []string{text}
		entry := holdPlanFor(t, w, requestFor(t, w), Policy{}).Entries[0]
		if entry.ResultConsumed || !entry.HoldEligible {
			t.Fatal("literal text disabled a usable hold", text, entry)
		}
	}
}

func TestHoldResultConsumersAreUnarmedAtAdmission(t *testing.T) {
	t.Parallel()
	for _, text := range []string{"{{tasks.producer.outputs.result}}", "{{=steps['producer'].outputs['result']}}", "{{=tasks[\"producer\"]\n.outputs.result}}"} {
		w := simpleWorkflow()
		w.Spec.Templates[0].Container.Args = []string{text}
		entry := holdPlanFor(t, w, requestFor(t, w), Policy{}).Entries[0]
		if !entry.ResultConsumed || entry.HoldEligible || entry.UnarmedReason() != "not armed: consumes outputs.result" {
			t.Fatal("result consumer offered an unusable hold", text, entry)
		}
	}
}

func TestHoldUnresolvedOutputPathsAreUnarmedAtAdmission(t *testing.T) {
	t.Parallel()
	for _, output := range []struct{ path, workdir, refusal string }{
		{"result", "/work/src", ""},
		{"/work/src/result", "", ""},
		{"/tmp/result", "", ""},
		{"{{inputs.parameters.path}}", "/work/src", "has unresolved output paths"},
		{"result", "", "has unresolved output paths"},
		{"/work/src", "/work/src", "has unresolved output paths"},
	} {
		w := sourceWorkflow()
		leaf := &w.Spec.Templates[0]
		leaf.Container.WorkingDir = output.workdir
		leaf.Outputs.Parameters = []wf.Parameter{{Name: "result", ValueFrom: &wf.ValueFrom{Path: output.path}}}
		entry := holdPlanFor(t, w, requestFor(t, w), Policy{}).Entries[0]
		if entry.HoldEligible != (output.refusal == "") || string(entry.HoldRefusal) != output.refusal {
			t.Fatal("admission and patch capture disagree", output, entry)
		}
	}
}

func TestHoldUnsupportedGlobalSubstitutionsAreUnarmedAtAdmission(t *testing.T) {
	t.Parallel()
	for _, tag := range []string{"{{workflow.name}}", "{{workflow.namespace}}", "{{workflow.uid}}", "{{=sprig.upper('branch')}}"} {
		w := simpleWorkflow()
		w.Spec.TemplateDefaults = &wf.Template{Container: &core.Container{Env: []core.EnvVar{{Name: "GLOBAL", Value: tag}}}}
		p, err := Prepare(t.Context(), requestFor(t, w), Policy{}, identityHooks())
		if err != nil {
			t.Fatal("ordinary execution must remain admitted", err)
		}
		entry := p.View().Plan.Entries[0]
		if entry.HoldEligible || entry.UnarmedReason() != "not armed: has unsupported globals" {
			t.Fatal("unsupported global offered an unusable hold", tag, entry)
		}
		// Argo leaves spec.templates unchanged, so globals there are safe.
		w.Spec.TemplateDefaults = nil
		w.Spec.Templates[0].Container.Env = []core.EnvVar{{Name: "GLOBAL", Value: tag}}
		if !holdPlanFor(t, w, requestFor(t, w), Policy{}).Entries[0].HoldEligible {
			t.Fatal("local template global disabled a usable hold", tag)
		}
	}
}

func TestHoldSealedParameterSubstitutionsRemainEligible(t *testing.T) {
	t.Parallel()
	for _, tag := range []string{"{{workflow.parameters.oberth-trigger}}", "{{workflow.parameters.message}}"} {
		w := simpleWorkflow()
		w.Spec.Arguments.Parameters = []wf.Parameter{{Name: "message", Value: wf.AnyStringPtr("ordinary")}}
		w.Spec.TemplateDefaults = &wf.Template{Container: &core.Container{Env: []core.EnvVar{{Name: "MESSAGE", Value: tag}}}}
		p, err := Prepare(t.Context(), requestFor(t, w), Policy{}, identityHooks())
		if err != nil || !p.View().Plan.Entries[0].HoldEligible {
			t.Fatal("supported parameter substitution disabled a usable hold", tag, err)
		}
	}
}
