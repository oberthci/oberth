package argoworkflow

import (
	"path/filepath"
	"strings"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"k8s.io/apimachinery/pkg/util/intstr"
)

func deadlineWorkflow() *wf.Workflow {
	w := simpleWorkflow()
	w.Spec.TemplateDefaults = &wf.Template{ActiveDeadlineSeconds: new(intstr.FromInt32(73))}
	w.Spec.Entrypoint = "graph"
	w.Spec.Templates = append(w.Spec.Templates,
		wf.Template{Name: "graph", DAG: &wf.DAGTemplate{Tasks: []wf.DAGTask{{Name: "run", Template: "sequence"}}}},
		wf.Template{Name: "sequence", Steps: []wf.ParallelSteps{{Steps: []wf.WorkflowStep{{Name: "work", Template: "main"}}}}},
	)
	return w
}

func TestPinnedControllerAppliesDefaultPodDeadline(t *testing.T) {
	directory := t.TempDir()
	writeControllerJSON(t, directory, "deadline", deadlineWorkflow())
	command := controllerFixture.Command(controllerContext(t), t, "-test.count=1", "-test.timeout=180s", "-test.run=^TestOberthDefaultPodDeadline$", "-test.v")
	command.Env = append(command.Env, "OBERTH_DEADLINE_CASE="+filepath.Join(directory, "deadline.json"))
	out, err := controllerOutput(command)
	if err != nil {
		t.Fatalf("controller deadline test failed: %v\n%s", err, out)
	}
	t.Log(string(out))
}

func TestDefaultDeadlinePreservesControllerFixture(t *testing.T) {
	w := deadlineWorkflow()
	got, err := Prepare(t.Context(), requestFor(t, w), Policy{}, identityHooks())
	if err != nil {
		t.Fatal(err)
	}
	spec := got.View().Workflow.Spec
	if spec.TemplateDefaults.ActiveDeadlineSeconds.String() != "73" {
		t.Fatal("lost the shared Pod deadline")
	}
	for _, template := range spec.Templates {
		if template.ActiveDeadlineSeconds != nil {
			t.Fatal("wrote an inherited deadline into", template.Name)
		}
	}
}

func TestDefaultDeadlineOnlySkipsInheritedOrchestratorLimits(t *testing.T) {
	w := deadlineWorkflow()
	w.Spec.Templates[0].ActiveDeadlineSeconds = new(intstr.FromInt32(29))
	got, err := Prepare(t.Context(), requestFor(t, w), Policy{}, identityHooks())
	if err != nil {
		t.Fatal(err)
	}
	spec := got.View().Workflow.Spec
	if spec.TemplateDefaults.ActiveDeadlineSeconds.String() != "73" || spec.Templates[0].ActiveDeadlineSeconds.String() != "29" || spec.Templates[1].ActiveDeadlineSeconds != nil || spec.Templates[2].ActiveDeadlineSeconds != nil {
		t.Fatal("validation rewrote the submitted deadline")
	}
	for i := range w.Spec.Templates {
		bad := w.DeepCopy()
		limit := 73
		if i == 0 {
			limit = -1
		}
		bad.Spec.Templates[i].ActiveDeadlineSeconds = new(intstr.FromInt(limit))
		if _, err := Prepare(t.Context(), requestFor(t, bad), Policy{}, identityHooks()); err == nil {
			t.Fatal("lost explicit deadline validation", i)
		}
	}
}

func TestDefaultFieldRefusalIdentifiesOriginAndKind(t *testing.T) {
	for _, tc := range []struct{ kind, field string }{
		{"dag", "timeout"}, {"steps", "timeout"}, {"dag", "source"}, {"steps", "source"},
		{"resource", "source"}, {"resource", "source without path"},
	} {
		t.Run(tc.kind+"/"+tc.field, func(t *testing.T) {
			checkInheritedRefusal(t, tc.kind, tc.field)
		})
	}
}

func checkInheritedRefusal(t *testing.T, kind, field string) {
	t.Helper()
	w := deadlineWorkflow()
	p := Policy{}
	switch kind {
	case "dag":
		w.Spec.Templates[1].DAG.Tasks[0].Template = "main"
		w.Spec.Templates = w.Spec.Templates[:2]
	case "steps":
		w.Spec.Entrypoint = "sequence"
		w.Spec.Templates = append(w.Spec.Templates[:1], w.Spec.Templates[2])
	case "resource":
		r, fixture := resourceWorkflow("apiVersion: example.test/v1\nkind: Widget\nmetadata: {name: job, namespace: resources}")
		w, p = r, fixture.Policy
	}
	w.Spec.TemplateDefaults = &wf.Template{Timeout: "30s"}
	if field != "timeout" {
		a := mainSource()
		if field == "source without path" {
			a.Path, a.Mode = "", nil
			field = "source"
		}
		w.Spec.TemplateDefaults = &wf.Template{Inputs: wf.Inputs{Artifacts: wf.Artifacts{a}}}
	}
	r := requestFor(t, w)
	hooks := identityHooks()
	if kind == "resource" {
		r.IdentityRequest.ResourceAccount = "resources"
	}
	if field == "source" {
		hooks = sourceHooks(boundEvidence(r, sourcecontract.Descriptor{Version: 1, Kind: sourcecontract.Main}))
	}
	_, err := Prepare(t.Context(), r, p, hooks)
	requireDefaultFinding(t, err, kind, field)
}

func requireDefaultFinding(t *testing.T, err error, kind, field string) {
	t.Helper()
	for _, f := range admissionFindings(t, err) {
		message := f.Reason + " " + f.Remedy
		if strings.Contains(message, "templateDefaults") && strings.Contains(message, kind) && strings.Contains(message, field) {
			return
		}
	}
	t.Fatal("missing default and template type", err)
}

func TestExplicitFieldsDoNotBlameDefaults(t *testing.T) {
	for _, field := range []string{"timeout", "source"} {
		w := deadlineWorkflow()
		w.Spec.TemplateDefaults = &wf.Template{}
		own := &w.Spec.Templates[1]
		if field == "source" {
			own.Inputs.Artifacts = wf.Artifacts{mainSource()}
		} else {
			own.Timeout = "30s"
		}
		r := requestFor(t, w)
		_, err := Prepare(t.Context(), r, Policy{}, sourceHooks(boundEvidence(r, sourcecontract.Descriptor{Version: 1, Kind: sourcecontract.Main})))
		if err == nil || strings.Contains(err.Error(), "templateDefaults") {
			t.Fatal("misattributed explicit field", field, err)
		}
	}
}
