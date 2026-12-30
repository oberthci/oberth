package argoworkflow

import (
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	core "k8s.io/api/core/v1"
)

func reportWorkflow() *wf.Workflow {
	w := simpleWorkflow()
	s := &w.Spec.Templates[0]
	s.Metadata.Annotations = map[string]string{"oberth.ci/report": "journey"}
	s.Outputs.Parameters = []wf.Parameter{{Name: "journey", ValueFrom: &wf.ValueFrom{Path: "/tmp/result"}}}
	return w
}

func TestReportBindsAuthoredParameter(t *testing.T) {
	for _, opt := range []bool{false, true} {
		w := reportWorkflow()
		want := "journey"
		if !opt {
			w.Spec.Templates[0].Metadata.Annotations = nil
			want = ""
		}
		p, err := Prepare(t.Context(), requestFor(t, w), Policy{}, identityHooks())
		if err != nil {
			t.Fatal(err)
		}
		if got := p.View().Plan.Entries[0].ReportParameter; got != want {
			t.Fatal(got, want)
		}
	}
	w := reportWorkflow()
	w.Spec.Templates[0].Metadata.Annotations["oberth.ci/report"] = "absent"
	_, err := Prepare(t.Context(), requestFor(t, w), Policy{}, identityHooks())
	requireCode(t, err, "report_parameter")
}

func TestReportRefusesSecretRoutes(t *testing.T) {
	for _, peer := range []bool{false, true} {
		w := reportWorkflow()
		secret := &w.Spec.Templates[0]
		if peer {
			w.Spec.Templates = append(w.Spec.Templates, simpleWorkflow().Spec.Templates[0])
			w.Spec.Templates[1].Name = "sibling"
			w.Spec.Templates = append(w.Spec.Templates, wf.Template{Name: "group", DAG: &wf.DAGTemplate{Tasks: []wf.DAGTask{{Name: "first", Template: "main"}, {Name: "second", Template: "sibling"}}}})
			w.Spec.Entrypoint = "group"
			secret = &w.Spec.Templates[1]
		}
		secret.Container.Env = []core.EnvVar{{Name: "TOKEN", ValueFrom: &core.EnvVarSource{SecretKeyRef: &core.SecretKeySelector{LocalObjectReference: core.LocalObjectReference{Name: "auth"}, Key: "key"}}}}
		r := requestFor(t, w)
		r.Grants = []admissioncontract.GrantEvidence{clusterGrant("*", "cluster-secret", "auth")}
		_, err := Prepare(t.Context(), r, Policy{}, identityHooks())
		requireCode(t, err, "report_secret")
	}
}
