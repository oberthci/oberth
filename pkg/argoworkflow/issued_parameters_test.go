package argoworkflow

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/runtimeconfig"
	"github.com/oberthci/oberth/internal/sourcecontract"
)

func TestHoldIssuedParameterCatalogue(t *testing.T) {
	w := simpleWorkflow()
	r := requestFor(t, w)
	r.ScheduledChild = true
	r.ScheduleEntry = "nightly"
	g := newGraph(t.Context(), w, r, Policy{SecretstoreAddress: "https://store.invalid"})
	g.inventory = &sourceInventory{usesSource: true}
	w.Spec.Arguments.Parameters = []wf.Parameter{{Name: "authored", Value: wf.AnyStringPtr("nonempty")}, {Name: "version", Value: wf.AnyStringPtr("v1.0.0")}}
	got := g.stampParameters(w, r)
	want := map[string]string{
		"{{workflow.parameters.oberth-ref}}": r.Ref, "{{workflow.parameters.oberth-sha}}": r.CommitSHA,
		"{{workflow.parameters.oberth-schedule}}": "nightly", "{{workflow.parameters.oberth-secretstore-address}}": "https://store.invalid",
		"{{workflow.parameters.oberth-source}}": sourcecontract.ScheduledLocator, "{{workflow.parameters.oberth-trigger}}": string(r.Trigger),
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatal("issued catalogue differs", got, want)
	}
	for _, value := range []string{"", " ", "{{workflow.name}}", "prefix{{workflow.parameters.authored}}"} {
		w := simpleWorkflow()
		g := newGraph(t.Context(), w, r, Policy{SecretstoreAddress: value})
		g.offlineValidation = true
		g.inventory = &sourceInventory{usesSource: true}
		r.RunID = value
		r.ScheduledChild = false
		got := g.stampParameters(w, r)
		if _, ok := got[SourceArtifactKey]; ok {
			t.Fatal("empty or expression source value was trusted")
		}
		if _, ok := got["{{workflow.parameters.oberth-secretstore-address}}"]; ok {
			t.Fatal("empty or expression address was trusted")
		}
	}
	r.ScheduleEntry = ""
	w = simpleWorkflow()
	g = newGraph(t.Context(), w, r, Policy{})
	g.inventory = &sourceInventory{}
	if got := g.stampParameters(w, r); len(got) != 1 || got["{{workflow.parameters.oberth-trigger}}"] != string(r.Trigger) {
		t.Fatal("absent parameters were trusted", got)
	}
}

func TestHoldIssuedParametersCannotBeShadowed(t *testing.T) {
	for _, name := range []string{"oberth-source", "oberth-ref", "oberth-sha", "oberth-schedule", "oberth-secretstore-address", "oberth-trigger"} {
		for _, scope := range []string{"workflow-value", "workflow-default", "workflow-valueFrom", "workflow-duplicate", "template-input", "global-output", "call-argument", "template-default", "installation-default"} {
			t.Run(name+"/"+scope, func(t *testing.T) { checkIssuedParameterShadow(t, name, scope) })
		}
	}
}

func checkIssuedParameterShadow(t *testing.T, name, scope string) {
	t.Helper()
	w := simpleWorkflow()
	p := wf.Parameter{Name: name, Value: wf.AnyStringPtr("authored-shadow")}
	switch scope {
	case "workflow-default":
		p.Value = nil
		p.Default = wf.AnyStringPtr("authored-shadow")
		w.Spec.Arguments.Parameters = []wf.Parameter{p}
	case "workflow-valueFrom":
		p.Value = nil
		p.ValueFrom = &wf.ValueFrom{Expression: "'authored-shadow'"}
		w.Spec.Arguments.Parameters = []wf.Parameter{p}
	case "workflow-value":
		w.Spec.Arguments.Parameters = []wf.Parameter{p}
	case "workflow-duplicate":
		w.Spec.Arguments.Parameters = []wf.Parameter{p, p}
	case "template-input":
		w.Spec.Templates[0].Inputs.Parameters = []wf.Parameter{p}
	case "global-output":
		p.Name = "result"
		p.GlobalName = name
		w.Spec.Templates[0].Outputs.Parameters = []wf.Parameter{p}
	case "call-argument":
		w.Spec.Templates = append(w.Spec.Templates, wf.Template{Name: "pipeline", DAG: &wf.DAGTemplate{Tasks: []wf.DAGTask{{Name: "work", Template: w.Spec.Entrypoint, Arguments: wf.Arguments{Parameters: []wf.Parameter{p}}}}}})
		w.Spec.Entrypoint = "pipeline"
	case "template-default":
		w.Spec.TemplateDefaults = &wf.Template{Inputs: wf.Inputs{Parameters: []wf.Parameter{p}}}
	}
	r := requestFor(t, w)
	if scope == "installation-default" {
		r.Defaults = shadowParameterDefaults(t, p)
	}
	hooks := identityHooks()
	called := false
	hooks.TransformNative = func(context.Context, *wf.Workflow, admissioncontract.TransformInput) error { called = true; return nil }
	_, err := Prepare(t.Context(), r, Policy{}, hooks)
	if called || err == nil {
		t.Fatalf("authored parameter reached native transformation: called=%v error=%v", called, err)
	}
	requireCode(t, err, "reserved")
}

func shadowParameterDefaults(t *testing.T, p wf.Parameter) runtimeconfig.WorkflowDefaultsSnapshot {
	t.Helper()
	base := simpleWorkflow()
	base.Spec.Arguments.Parameters = []wf.Parameter{p}
	raw, err := json.Marshal(base)
	if err != nil {
		t.Fatal(err)
	}
	canonical, err := sourcecontract.CanonicalJSON(json.RawMessage(raw))
	if err != nil {
		t.Fatal(err)
	}
	return runtimeconfig.WorkflowDefaultsSnapshot{WorkflowDefaults: raw, Digest: sourcecontract.Digest(canonical)}
}
