package argoworkflow

import (
	"os"
	"strings"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"

	"github.com/oberthci/oberth/internal/admissioncontract"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func holdChannelWorkflow(t *testing.T, name string) *wf.Workflow {
	t.Helper()
	document, err := os.ReadFile("../../internal/argojob/testdata/hold-arming/" + name + ".yaml")
	if err != nil {
		t.Fatal(err)
	}
	w, err := Decode(document)
	if err != nil {
		t.Fatal(err)
	}
	return w
}

func checkChannelRefusal(t *testing.T, w *wf.Workflow, name, reason string) {
	t.Helper()
	plan := holdPlanFor(t, w, requestFor(t, w), Policy{})
	for _, entry := range plan.Entries {
		if entry.Name == name {
			if entry.HoldEligible != (reason == "") || entry.HoldRefusal != admissioncontract.HoldRefusal(reason) {
				t.Fatalf("%s: eligible=%t reason=%q, want %q", name, entry.HoldEligible, entry.HoldRefusal, reason)
			}
			return
		}
	}
	t.Fatal("missing channel consumer", name)
}

func TestHoldObjectIdentityAndPersistence(t *testing.T) {
	for _, tc := range []struct {
		name, before, after, reason string
	}{
		{"same run name", "", "", "input from a secret step"},
		{"same run uid", "{{workflow.name}}", "{{workflow.uid}}", "input from a secret step"},
		{"persisted name", "relay-{{workflow.name}}", "relay", "input origin unknown"},
		{"different name", "relay-{{workflow.name}}", "different-{{workflow.name}}", ""},
		{"different namespace", "namespace: ci", "namespace: other", ""},
		{"different kind", "kind: ConfigMap", "kind: Widget", ""},
		{"different version", "apiVersion: v1", "apiVersion: example.test/v1", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := holdChannelWorkflow(t, "relay")
			if tc.before != "" {
				w.Spec.Templates[3].Resource.Manifest = strings.ReplaceAll(w.Spec.Templates[3].Resource.Manifest, tc.before, tc.after)
				if tc.name == "persisted name" || tc.name == "same run uid" {
					w.Spec.Templates[2].Resource.Manifest = strings.ReplaceAll(w.Spec.Templates[2].Resource.Manifest, tc.before, tc.after)
				}
			}
			checkChannelRefusal(t, w, "use", tc.reason)
		})
	}
}

func TestHoldObjectManifestReferences(t *testing.T) {
	for _, action := range []string{"create", "apply", "patch", "replace"} {
		for _, reference := range []string{"{{inputs.parameters.t}}", "{{=sprig.b64enc(inputs.parameters['t'])}}", "{{=inputs.parameters['t'] + 'suffix'}}"} {
			t.Run(action+"/"+reference, func(t *testing.T) {
				w := holdChannelWorkflow(t, "relay")
				writer := &w.Spec.Templates[2]
				writer.Resource.Action = action
				writer.Resource.Manifest = strings.ReplaceAll(writer.Resource.Manifest, "{{=sprig.b64enc(inputs.parameters['t'])}}", reference)
				checkChannelRefusal(t, w, "use", "input from a secret step")
				// A public manifest must not taint the same object identity.
				w.Spec.Templates[0].DAG.Tasks[1].Arguments.Parameters[0].Value = wf.AnyStringPtr("public")
				checkChannelRefusal(t, w, "use", "")
			})
		}
	}
}

func TestHoldGeneratedObjectAlias(t *testing.T) {
	for _, name := range []string{"relay-12345", "public-12345"} {
		t.Run(name, func(t *testing.T) {
			w := holdChannelWorkflow(t, "relay")
			w.Spec.Templates[2].Resource.Manifest = strings.ReplaceAll(w.Spec.Templates[2].Resource.Manifest, "name: relay-{{workflow.name}}", "generateName: relay-")
			w.Spec.Templates[3].Resource.Manifest = strings.ReplaceAll(w.Spec.Templates[3].Resource.Manifest, "relay-{{workflow.name}}", name)
			reason := ""
			if strings.HasPrefix(name, "relay-") {
				reason = "input origin unknown"
			}
			checkChannelRefusal(t, w, "use", reason)
		})
	}
}

func TestHoldPersistedObjectFutureWriter(t *testing.T) {
	w := holdChannelWorkflow(t, "relay")
	for _, index := range []int{2, 3} {
		w.Spec.Templates[index].Resource.Manifest = strings.ReplaceAll(w.Spec.Templates[index].Resource.Manifest, "relay-{{workflow.name}}", "relay")
	}
	tasks := w.Spec.Templates[0].DAG.Tasks
	tasks[1].Dependencies = []string{"tok", "use"}
	tasks[2].Dependencies = nil
	checkChannelRefusal(t, w, "use", "input origin unknown")
}

func TestHoldPersistedObjectFutureVolumeRelay(t *testing.T) {
	w := holdChannelWorkflow(t, "relay")
	for _, index := range []int{2, 3} {
		w.Spec.Templates[index].Resource.Manifest = strings.ReplaceAll(w.Spec.Templates[index].Resource.Manifest, "relay-{{workflow.name}}", "relay")
	}
	later := *w.Spec.Templates[1].DeepCopy()
	later.Name, later.Container.Env = "later", nil
	later.Container.Command = []string{"sh", "-c", "cat /shared/t > /tmp/t"}
	later.Container.VolumeMounts = []core.VolumeMount{{Name: "shared", MountPath: "/shared"}}
	w.Spec.Templates[1].Container.VolumeMounts = later.Container.VolumeMounts
	w.Spec.Templates = append(w.Spec.Templates, later)
	w.Spec.VolumeClaimTemplates = []core.PersistentVolumeClaim{{ObjectMeta: meta.ObjectMeta{Name: "shared"}}}
	tasks := w.Spec.Templates[0].DAG.Tasks
	tasks[0].Dependencies = []string{"use"}
	tasks[1].Dependencies = []string{"later"}
	tasks[1].Arguments.Parameters[0].Value = wf.AnyStringPtr("{{tasks.later.outputs.parameters.t}}")
	tasks[2].Dependencies = nil
	w.Spec.Templates[0].DAG.Tasks = append(tasks, wf.DAGTask{Name: "later", Template: "later", Dependencies: []string{"tok"}})
	checkChannelRefusal(t, w, "use", "input origin unknown")
}

func TestHoldFailureTextOrigins(t *testing.T) {
	for _, root := range []string{"steps", "tasks"} {
		for _, field := range []string{"message", "exitCode"} {
			for _, expression := range []bool{false, true} {
				reference := root + ".tok." + field
				if expression {
					reference = "=" + root + "['tok']." + field
				}
				t.Run(reference, func(t *testing.T) {
					w := holdChannelWorkflow(t, "expr")
					w.Spec.Templates[0].Steps[1].Steps[0].Arguments.Parameters[0].Value = wf.AnyStringPtr("{{" + reference + "}}")
					w.Spec.Templates[1].Outputs = wf.Outputs{}
					checkChannelRefusal(t, w, "lit", "input origin unknown")
				})
			}
		}
	}
	// This choice is unconditional: a workflow without a known secret step
	// still cannot certify arbitrary runtime diagnostic text as public.
	w := simpleWorkflow()
	w.Spec.Templates[0].Container.Args = []string{"{{workflow.failures}}"}
	checkChannelRefusal(t, w, "main", "input origin unknown")
}

func TestHoldExpressionLiteralChains(t *testing.T) {
	for _, tc := range []struct {
		value, reason string
	}{
		{"workflow.parameters['mode']=='a' ? workflow.parameters['other'] : ''", ""},
		{"workflow.parameters.mode == 'a' ? workflow.parameters.other : ''", ""},
		{"steps['tok'].status=='Succeeded' ? steps['tok'].outputs.parameters['t'] : '{}'", "input from a secret step"},
		{"steps.tok.status", ""},
		{"toJson(steps)", "input origin unknown"},
		{"workflow.parameters[workflow.parameters.mode]", "input origin unknown"},
		{"workflow.parameters?.mode", "input origin unknown"},
		{"steps?.tok.outputs.parameters.t", "input origin unknown"},
		{"steps['tok'].outputs.parameters['t'].length", "input origin unknown"},
		{"workflow.name", "input origin unknown"},
		{"$env['workflow'].parameters.mode", "input origin unknown"},
		{"toJson(inputs)", "input origin unknown"},
		{"toJson(outputs)", "input origin unknown"},
	} {
		t.Run(tc.value, func(t *testing.T) {
			w := holdChannelWorkflow(t, "expr")
			w.Spec.Templates[0].Steps[1].Steps[0].Arguments.Parameters[0].Value = wf.AnyStringPtr("{{=" + tc.value + "}}")
			checkChannelRefusal(t, w, "lit", tc.reason)
		})
	}
}
