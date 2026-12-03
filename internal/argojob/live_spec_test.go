package argojob_test

import (
	"encoding/json"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	core "k8s.io/api/core/v1"

	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/publicerr"
)

func resumeWithDefaultEnv(t *testing.T, env []core.EnvVar, params ...wf.Parameter) argojob.ResumeInput {
	t.Helper()
	var w wf.Workflow
	compositionOK(t, json.Unmarshal([]byte(resumeDAG), &w))
	w.Spec.TemplateDefaults = &wf.Template{Container: &core.Container{Env: env}}
	w.Spec.Arguments.Parameters = params
	document, err := json.Marshal(w)
	compositionOK(t, err)
	return resumeFixture(t, string(document))
}

func TestResumeUnsupportedGlobalsRemainLiteral(t *testing.T) {
	for _, test := range []struct {
		name, tag, resolved string
	}{
		{"expression", "{{=sprig.upper('branch')}}", "BRANCH"},
		{"expression with missing global", "{{=workflow.namespace==nil ? 'divergent' : 'argo'}}", "divergent"},
		{"workflow name", "{{workflow.name}}", ""},
		{"unknown tag", "{{unknown}}", "unsealed"},
		{"whitespace tag", "{{ workflow.parameters.oberth-trigger }}", "branch"},
	} {
		t.Run(test.name, func(t *testing.T) {
			in := resumeWithDefaultEnv(t, []core.EnvVar{
				{Name: "TRIGGER", Value: "{{workflow.parameters.oberth-trigger}}"},
				{Name: "OTHER", Value: test.tag},
			})
			in.Workflow.Spec.TemplateDefaults.Container.Env[0].Value = "branch"
			before := in.Sealed.Workflow.DeepCopy()
			live := in.Workflow.DeepCopy()
			// Resolving TRIGGER forces the fallback comparison. The other tag
			// must stay literal, with no expression evaluation or Argo logger.
			_, err := argojob.PlanResume(t.Context(), in)
			compositionOK(t, err)
			if !jsonEqual(t, before, in.Sealed.Workflow) || !jsonEqual(t, live, in.Workflow) {
				t.Fatal("comparison mutated a Workflow")
			}
			resolved := test.resolved
			if test.tag == "{{workflow.name}}" {
				resolved = in.Workflow.Name
			}
			in.Workflow.Spec.TemplateDefaults.Container.Env[1].Value = resolved
			_, err = argojob.PlanResume(t.Context(), in)
			const detail = "live spec differs: spec.templateDefaults.container.env[1].value"
			if err == nil || refusalReason(t, err) != argojob.ReasonResumeChanged || publicerr.Classify(err).Detail != detail {
				t.Fatal("unsupported resolution was not refused with its field", err)
			}
		})
	}
}

func TestResumeParameterSubstitutionIsQuotedAndSinglePass(t *testing.T) {
	for _, test := range []struct {
		name, value string
	}{
		{"JSON injection", `a","name":"INJ`},
		{"escapes", "quote\" slash\\ newline\n tab\t <>& snowman ☃"},
		{"parameter tag", "{{workflow.parameters.second}}"},
		{"expression tag", "{{=sprig.upper('branch')}}"},
	} {
		t.Run(test.name, func(t *testing.T) {
			in := resumeWithDefaultEnv(t, []core.EnvVar{{
				Name: "VALUE", Value: "prefix/{{workflow.parameters.first}}/{{workflow.parameters.first}}/suffix",
			}},
				wf.Parameter{Name: "first", Value: wf.AnyStringPtr(test.value)},
				wf.Parameter{Name: "second", Value: wf.AnyStringPtr("expanded")},
			)
			in.Workflow.Spec.TemplateDefaults.Container.Env[0].Value = "prefix/" + test.value + "/" + test.value + "/suffix"
			if test.name == "parameter tag" {
				// The tag already present in the original arguments resolves,
				// while copies inserted into the environment stay literal.
				in.Workflow.Spec.Arguments.Parameters[0].Value = wf.AnyStringPtr("expanded")
			}
			_, err := argojob.PlanResume(t.Context(), in)
			compositionOK(t, err)
			// Even when a live argument could explain the value, only the
			// sealed argument can authorize a substitution.
			in.Workflow.Spec.Arguments.Parameters[0].Value = wf.AnyStringPtr("tampered")
			in.Workflow.Spec.TemplateDefaults.Container.Env[0].Value = "prefix/tampered/tampered/suffix"
			_, err = argojob.PlanResume(t.Context(), in)
			if err == nil || refusalReason(t, err) != argojob.ReasonResumeChanged {
				t.Fatal("live argument authorized a substitution", err)
			}
		})
	}
}
