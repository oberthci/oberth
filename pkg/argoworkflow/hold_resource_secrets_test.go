package argoworkflow

import (
	"strings"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	core "k8s.io/api/core/v1"
)

func resourceOutputWorkflow() *wf.Workflow {
	w := simpleWorkflow()
	consumer := *w.Spec.Templates[0].DeepCopy()
	consumer.Name = "consumer"
	consumer.Inputs.Parameters = []wf.Parameter{{Name: "value"}}
	consumer.Container.Args = []string{"{{inputs.parameters.value}}"}
	producer := wf.Template{Name: "producer", Resource: &wf.ResourceTemplate{Action: "create", Manifest: "apiVersion: kubevirt.io/v1\nkind: VirtualMachineInstance\nmetadata: {name: vm, namespace: resources}\n"},
		Outputs: wf.Outputs{Parameters: []wf.Parameter{{Name: "value", ValueFrom: &wf.ValueFrom{JSONPath: "{.metadata.name}"}}}}}
	group := wf.Template{Name: "group", DAG: &wf.DAGTemplate{Tasks: []wf.DAGTask{
		{Name: "produce", Template: producer.Name},
		{Name: "consume", Template: consumer.Name, Depends: "produce", Arguments: wf.Arguments{Parameters: []wf.Parameter{{Name: "value", Value: wf.AnyStringPtr("{{tasks.produce.outputs.parameters.value}}")}}}},
	}}}
	w.Spec.Entrypoint, w.Spec.Templates = group.Name, []wf.Template{producer, consumer, group}
	return w
}

func TestHoldResourceOutputProvenance(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*wf.Template)
		secret bool
	}{
		{"vm name", func(*wf.Template) {}, false},
		{"secret metadata", func(p *wf.Template) { p.Resource.Manifest = "apiVersion: v1\nkind: Secret\n" }, true},
		{"get Secret data", func(p *wf.Template) {
			p.Resource.Action, p.Resource.Manifest = "get", "apiVersion: v1\nkind: Secret\n"
			p.Outputs.Parameters[0].ValueFrom.JSONPath = ".data.x"
		}, true},
		{"templated kind", func(p *wf.Template) { p.Resource.Manifest = "apiVersion: v1\nkind: '{{inputs.parameters.kind}}'\n" }, true},
		{"templated version", func(p *wf.Template) {
			p.Resource.Manifest = "apiVersion: '{{inputs.parameters.version}}'\nkind: Widget\n"
		}, true},
		{"unparseable", func(p *wf.Template) { p.Resource.Manifest = "[" }, true},
		{"missing kind", func(p *wf.Template) { p.Resource.Manifest = "apiVersion: v1\n" }, true},
		{"multiple documents", func(p *wf.Template) { p.Resource.Manifest += "---\nkind: Secret\n" }, true},
		{"json data", func(p *wf.Template) { p.Outputs.Parameters[0].ValueFrom.JSONPath = "{.data.x}" }, true},
		{"json stringData", func(p *wf.Template) { p.Outputs.Parameters[0].ValueFrom.JSONPath = "{.stringData.x}" }, true},
		{"json bracket data", func(p *wf.Template) { p.Outputs.Parameters[0].ValueFrom.JSONPath = "{['data']['x']}" }, true},
		{"jq data", func(p *wf.Template) { p.Outputs.Parameters[0].ValueFrom = &wf.ValueFrom{JQFilter: ".data.x"} }, true},
		{"jq bracket data", func(p *wf.Template) { p.Outputs.Parameters[0].ValueFrom = &wf.ValueFrom{JQFilter: `.["stringData"].x`} }, true},
		{"jq quoted data", func(p *wf.Template) { p.Outputs.Parameters[0].ValueFrom = &wf.ValueFrom{JQFilter: `."data".x`} }, true},
		{"jq metadata", func(p *wf.Template) { p.Outputs.Parameters[0].ValueFrom = &wf.ValueFrom{JQFilter: ".metadata.name"} }, false},
		{"no outputs", func(p *wf.Template) { p.Resource.Manifest = "["; p.Outputs = wf.Outputs{} }, false},
		{"literal output", func(p *wf.Template) {
			p.Resource.Manifest = "kind: Secret\n"
			p.Outputs.Parameters[0] = wf.Parameter{Name: "value", Value: wf.AnyStringPtr("literal")}
		}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := resourceOutputWorkflow()
			tc.change(&w.Spec.Templates[0])
			if !holdHasOutputs(&w.Spec.Templates[0]) {
				w.Spec.Templates[2].DAG.Tasks[1].Arguments.Parameters[0].Value = wf.AnyStringPtr("literal")
			}
			plan := holdPlanFor(t, w, requestFor(t, w), Policy{})
			if plan.Entries[0].SecretRoute != tc.secret || plan.Entries[1].HoldEligible == tc.secret || plan.Entries[1].SecretRoute != tc.secret {
				t.Fatal("resource output provenance classified incorrectly", plan)
			}
		})
	}
}

func TestHoldSecretResourceActionsAndArtifacts(t *testing.T) {
	for _, action := range []string{"get", "patch", "apply", "create", "replace", "delete"} {
		for _, output := range []string{"parameter", "artifact", "none"} {
			t.Run(action+"/"+output, func(t *testing.T) {
				p := resourceOutputWorkflow().Spec.Templates[0]
				p.Resource.Action, p.Resource.Manifest = action, "apiVersion: v1\nkind: Secret\n"
				p.Outputs.Parameters[0].ValueFrom.JSONPath = "{.data.x}"
				if output != "parameter" {
					p.Outputs = wf.Outputs{}
					if output == "artifact" {
						p.Outputs.Artifacts = []wf.Artifact{{Name: "value", Path: "/tmp/value"}}
					}
				}
				if holdResourceSecret(&p) != (output != "none") {
					t.Fatal("Secret outputs escaped producer rule", p)
				}
			})
		}
	}
}

func TestHoldAuthoredServiceAccountDoesNotTaintProvenance(t *testing.T) {
	for _, route := range []string{"none", "parameter", "artifact", "writable volume", "readonly volume"} {
		t.Run(route, func(t *testing.T) {
			w := resourceOutputWorkflow()
			p, consumer := &w.Spec.Templates[0], &w.Spec.Templates[1]
			p.Resource, p.Container, p.ServiceAccountName = nil, consumer.Container.DeepCopy(), "authored"
			p.Container.Args, p.Inputs = nil, wf.Inputs{}
			p.Outputs.Parameters[0].ValueFrom = &wf.ValueFrom{Path: "/tmp/value"}
			if route != "parameter" {
				p.Outputs = wf.Outputs{}
				w.Spec.Templates[2].DAG.Tasks[1].Arguments.Parameters[0].Value = wf.AnyStringPtr("literal")
			}
			if route == "artifact" {
				p.Outputs.Artifacts = []wf.Artifact{{Name: "value", Path: "/tmp/value"}}
				consumer.Inputs.Artifacts = []wf.Artifact{{Name: "value", Path: "/input/value"}}
				w.Spec.Templates[2].DAG.Tasks[1].Arguments.Artifacts = []wf.Artifact{{Name: "value", From: "{{tasks.produce.outputs.artifacts.value}}"}}
			}
			refusal := ""
			if strings.HasSuffix(route, "volume") {
				refusal = "shared storage"
				w.Spec.Volumes = []core.Volume{{Name: "shared", VolumeSource: core.VolumeSource{PersistentVolumeClaim: &core.PersistentVolumeClaimVolumeSource{ClaimName: "cache"}}}}
				p.Container.VolumeMounts = []core.VolumeMount{{Name: "shared", MountPath: "/shared", ReadOnly: route == "readonly volume"}}
				consumer.Container.VolumeMounts = []core.VolumeMount{{Name: "shared", MountPath: "/shared"}}
			}
			plan := holdPlanFor(t, w, requestFor(t, w), Policy{})
			if plan.Entries[0].SecretRoute || plan.Entries[1].SecretRoute {
				t.Fatal("account output/volume provenance classified incorrectly", plan)
			}
			if plan.Entries[1].HoldEligible != (refusal == "") || string(plan.Entries[1].HoldRefusal) != refusal {
				t.Fatal("wrong consumer storage eligibility", plan)
			}
		})
	}
}

func TestHoldResourceEncodedInputPreservesProvenance(t *testing.T) {
	for _, value := range []string{"literal", "{{tasks.secret.outputs.parameters.value}}", "{{inputs.parameters.missing}}"} {
		t.Run(value, func(t *testing.T) {
			w := resourceOutputWorkflow()
			p := &w.Spec.Templates[0]
			p.Inputs.Parameters = []wf.Parameter{{Name: "cloud-init"}}
			w.Spec.Templates[2].DAG.Tasks[0].Arguments.Parameters = []wf.Parameter{{Name: "cloud-init", Value: wf.AnyStringPtr(value)}}
			p.Resource.Manifest += "spec:\n  userDataBase64: \"{{=sprig.b64enc(inputs.parameters['cloud-init'])}}\"\n"
			secret := *w.Spec.Templates[1].DeepCopy()
			secret.Name, secret.Inputs, secret.Container.Args = "secret", wf.Inputs{}, nil
			secret.Container.Env = []core.EnvVar{{Name: "KEY", ValueFrom: &core.EnvVarSource{SecretKeyRef: &core.SecretKeySelector{LocalObjectReference: core.LocalObjectReference{Name: "private"}, Key: "key"}}}}
			secret.Outputs.Parameters = []wf.Parameter{{Name: "value", ValueFrom: &wf.ValueFrom{Path: "/tmp/key"}}}
			w.Spec.Templates = append(w.Spec.Templates, secret)
			w.Spec.Templates[2].DAG.Tasks = append(w.Spec.Templates[2].DAG.Tasks, wf.DAGTask{Name: "secret", Template: "secret"})
			plan := holdPlanFor(t, w, requestFor(t, w), Policy{})
			for _, entry := range plan.Entries {
				if entry.Template == "consumer" && (entry.HoldEligible != (value == "literal") || entry.SecretRoute != strings.Contains(value, "tasks.secret")) {
					t.Fatal("encoded input lost its provenance", plan)
				}
			}
		})
	}
}
