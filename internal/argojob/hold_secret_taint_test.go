package argojob_test

import (
	"encoding/json"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	core "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func secretTaintWorkflow(shape string) *wf.Workflow {
	w := fixtureWorkflow("container")
	consumer := w.Spec.Templates[0]
	consumer.Name = "consumer"
	producer := *consumer.DeepCopy()
	producer.Name = "lint-and-guards-pass"
	producer.Metadata.Annotations = map[string]string{"oberth.ci/secret-paths": "oberth/policy/names"}
	producer.Container.Command = []string{"oberth", "secretstore", "exec"}
	producer.Container.Args = []string{"--", "sh", "-ec", `cat "$OBERTH_SECRET_1" > /tmp/data`}
	group := wf.Template{Name: "pipeline", DAG: &wf.DAGTemplate{Tasks: []wf.DAGTask{
		{Name: "produce", Template: producer.Name},
		{Name: "consume", Template: consumer.Name, Dependencies: []string{"produce"}},
	}}}
	if shape == "steps" {
		group.Steps = []wf.ParallelSteps{{Steps: []wf.WorkflowStep{{Name: "produce", Template: producer.Name}}}, {Steps: []wf.WorkflowStep{{Name: "consume", Template: consumer.Name}}}}
		group.DAG = nil
	}
	w.Spec.Entrypoint = group.Name
	w.Spec.Templates = []wf.Template{producer, consumer, group}
	return w
}

func taintConsumerArguments(w *wf.Workflow) *wf.Arguments {
	group := &w.Spec.Templates[2]
	if group.DAG != nil {
		return &group.DAG.Tasks[1].Arguments
	}
	return &group.Steps[1].Steps[0].Arguments
}

func checkTaintAdmission(t *testing.T, view admissioncontract.PreparedView, template, reason string) {
	t.Helper()
	found := false
	for _, entry := range view.Plan.Entries {
		if entry.Template == template {
			found = true
			if entry.HoldArmed || entry.HoldEligible || string(entry.HoldRefusal) != reason || len(entry.HoldRefusal) > 40 {
				t.Fatal("secret-taint bypass armed a consumer", entry)
			}
		}
	}
	if !found {
		t.Fatal("consumer missing from sealed admission", view.Plan)
	}
	checkArmedWrappers(t, view)
}

func TestHoldSecretParameterAdmission(t *testing.T) {
	for _, shape := range []string{"tasks", "steps"} {
		for _, output := range []string{"parameter", "global", "result", "expression", "env expression"} {
			for _, sink := range []string{"env", "args", "raw input"} {
				t.Run(shape+"/"+output+"/"+sink, func(t *testing.T) {
					checkSecretParameterAdmission(t, shape, output, sink)
				})
			}
		}
	}
}

func checkSecretParameterAdmission(t *testing.T, shape, output, sink string) {
	t.Helper()
	w := secretTaintWorkflow(shape)
	producer, consumer := &w.Spec.Templates[0], &w.Spec.Templates[1]
	producer.Outputs.Parameters = []wf.Parameter{{Name: "data", ValueFrom: &wf.ValueFrom{Path: "/tmp/data"}}}
	ref := "{{" + shape + ".produce.outputs.parameters.data}}"
	reason := "input from a secret step"
	switch output {
	case "global":
		producer.Outputs.Parameters[0].GlobalName = "data"
		ref = "{{workflow.outputs.parameters.data}}"
	case "result":
		ref = "{{" + shape + ".produce.outputs.result}}"
	case "expression":
		ref = "{{=" + shape + "['produce'].outputs.parameters.data}}"
	case "env expression":
		ref = "{{=$env['" + shape + "']['produce']['outputs']['parameters']['data']}}"
		reason = "input origin unknown"
	}
	consumer.Inputs.Parameters = []wf.Parameter{{Name: "data"}}
	taintConsumerArguments(w).Parameters = []wf.Parameter{{Name: "data", Value: wf.AnyStringPtr(ref)}}
	switch sink {
	case "env":
		consumer.Container.Env = []core.EnvVar{{Name: "DATA", Value: "{{inputs.parameters.data}}"}}
	case "args":
		consumer.Container.Args = []string{"{{inputs.parameters.data}}"}
	case "raw input":
		consumer.Inputs.Artifacts = []wf.Artifact{{Name: "data", Path: "/inputs/data", ArtifactLocation: wf.ArtifactLocation{Raw: &wf.RawArtifact{Data: "{{inputs.parameters.data}}"}}}}
		if reason == "input origin unknown" {
			reason = "input data: origin unknown"
		}
	}
	view := prepareDeadlineHold(t, w).View()
	checkTaintAdmission(t, view, "consumer", reason)
	if reason == "input from a secret step" && !view.Plan.Entries[1].SecretRoute {
		t.Fatal("parameter lineage lost its secret route", view.Plan)
	}
}

func TestHoldSecretSharedVolumeAdmission(t *testing.T) {
	for _, volume := range []string{"claim template", "granted pvc", "pvc alias", "readonly consumer", "init mount", "sidecar mount", "emptyDir", "unmounted"} {
		t.Run(volume, func(t *testing.T) {
			w := secretSharedVolumeWorkflow(volume)
			view := prepareDeadlineHold(t, w).View()
			if volume == "emptyDir" || volume == "unmounted" {
				if !view.Plan.Entries[1].HoldArmed {
					t.Fatal("independent Pod volume lost arming", view.Plan)
				}
				return
			}
			checkTaintAdmission(t, view, "consumer", "input from a secret step")
		})
	}
}

func secretSharedVolumeWorkflow(volume string) *wf.Workflow {
	w := secretTaintWorkflow("tasks")
	producer, consumer := &w.Spec.Templates[0], &w.Spec.Templates[1]
	mount := core.VolumeMount{Name: "shared", MountPath: "/shared"}
	producer.Container.VolumeMounts = []core.VolumeMount{mount}
	consumer.Container.VolumeMounts = []core.VolumeMount{mount}
	claim := core.Volume{Name: "shared", VolumeSource: core.VolumeSource{PersistentVolumeClaim: &core.PersistentVolumeClaimVolumeSource{ClaimName: "build-cache"}}}
	producer.Volumes, consumer.Volumes = []core.Volume{claim}, []core.Volume{claim}
	switch volume {
	case "claim template":
		producer.Volumes, consumer.Volumes = nil, nil
		w.Spec.VolumeClaimTemplates = []core.PersistentVolumeClaim{{ObjectMeta: meta.ObjectMeta{Name: "shared"}, Spec: core.PersistentVolumeClaimSpec{AccessModes: []core.PersistentVolumeAccessMode{core.ReadWriteOnce}, Resources: core.VolumeResourceRequirements{Requests: core.ResourceList{core.ResourceStorage: resource.MustParse("1Gi")}}}}}
	case "pvc alias":
		consumer.Volumes[0].Name = "alias"
		consumer.Container.VolumeMounts[0].Name = "alias"
	case "readonly consumer":
		consumer.Container.VolumeMounts[0].ReadOnly = true
	case "init mount":
		producer.InitContainers = []wf.UserContainer{{Container: core.Container{Name: "copy", Image: "example.test/copy:1", Command: []string{"true"}, VolumeMounts: producer.Container.VolumeMounts}}}
		producer.Container.VolumeMounts = nil
	case "sidecar mount":
		producer.Sidecars = []wf.UserContainer{{Container: core.Container{Name: "copy", Image: "example.test/copy:1", Command: []string{"true"}, VolumeMounts: producer.Container.VolumeMounts}}}
		producer.Container.VolumeMounts = nil
	case "emptyDir":
		producer.Volumes, consumer.Volumes = nil, nil
		w.Spec.Volumes = []core.Volume{{Name: "shared", VolumeSource: core.VolumeSource{EmptyDir: &core.EmptyDirVolumeSource{}}}}
	case "unmounted":
		producer.Container.VolumeMounts = nil
	}
	// A read-only named-claim consumer isolates the taint decision from
	// the independent writable shared-storage refusal.
	if volume != "claim template" && volume != "emptyDir" {
		consumer.Container.VolumeMounts[0].ReadOnly = true
	}
	return w
}

func TestHoldUnlinkedArtifactAdmission(t *testing.T) {
	for _, origin := range []string{"key only", "global artifact", "full location"} {
		t.Run(origin, func(t *testing.T) {
			w := secretTaintWorkflow("tasks")
			location := wf.ArtifactLocation{S3: &wf.S3Artifact{Key: "shared"}}
			w.Spec.Templates[0].Outputs.Artifacts = []wf.Artifact{{Name: "data", Path: "/tmp/data", ArtifactLocation: location}}
			w.Spec.Templates[1].Inputs.Artifacts = []wf.Artifact{{Name: "data", Path: "/inputs/data", ArtifactLocation: location}}
			switch origin {
			case "global artifact":
				w.Spec.Templates[0].Outputs.Artifacts[0].GlobalName = "shared"
				w.Spec.Templates[1].Inputs.Artifacts[0].S3 = nil
				taintConsumerArguments(w).Artifacts = []wf.Artifact{{Name: "data", From: "{{workflow.outputs.artifacts.shared}}"}}
			case "full location":
				w.Spec.Templates[1].Inputs.Artifacts[0].S3.Bucket = "outputs"
			}
			checkTaintAdmission(t, prepareDeadlineHold(t, w).View(), "consumer", "input data: origin unknown")
		})
	}
}

func TestHoldSecretNestedTemplateRefAdmission(t *testing.T) {
	for _, shape := range []string{"steps", "tasks"} {
		t.Run(shape, func(t *testing.T) {
			w := secretTaintWorkflow("tasks")
			w.Spec.Templates[0].Outputs.Parameters = []wf.Parameter{{Name: "data", ValueFrom: &wf.ValueFrom{Path: "/tmp/data"}}}
			consumer := &w.Spec.Templates[1]
			consumer.Inputs.Parameters = []wf.Parameter{{Name: "data"}}
			consumer.Container.Env = []core.EnvVar{{Name: "DATA", Value: "{{inputs.parameters.data}}"}}
			taintConsumerArguments(w).Parameters = []wf.Parameter{{Name: "data", Value: wf.AnyStringPtr("{{tasks.relay.outputs.parameters.data}}")}}
			w.Spec.Templates[2].DAG.Tasks[1].Dependencies = []string{"relay"}
			w.Spec.Templates[2].DAG.Tasks = append(w.Spec.Templates[2].DAG.Tasks, wf.DAGTask{Name: "relay", TemplateRef: &wf.TemplateRef{Name: "library", Template: "relay"}, Dependencies: []string{"produce"}, Arguments: wf.Arguments{Parameters: []wf.Parameter{{Name: "data", Value: wf.AnyStringPtr("{{tasks.produce.outputs.parameters.data}}")}}}})
			worker := *consumer.DeepCopy()
			worker.Name = "worker"
			worker.Outputs.Parameters = []wf.Parameter{{Name: "data", ValueFrom: &wf.ValueFrom{Path: "/tmp/data"}}}
			relay := wf.Template{Name: "relay", Inputs: consumer.Inputs, Outputs: wf.Outputs{Parameters: []wf.Parameter{{Name: "data", ValueFrom: &wf.ValueFrom{Parameter: "{{" + shape + ".worker.outputs.parameters.data}}"}}}}}
			args := wf.Arguments{Parameters: []wf.Parameter{{Name: "data", Value: wf.AnyStringPtr("{{inputs.parameters.data}}")}}}
			if shape == "steps" {
				relay.Steps = []wf.ParallelSteps{{Steps: []wf.WorkflowStep{{Name: "worker", Template: "worker", Arguments: args}}}}
			} else {
				relay.DAG = &wf.DAGTemplate{Tasks: []wf.DAGTask{{Name: "worker", Template: "worker", Arguments: args}}}
			}
			library := &wf.WorkflowTemplate{ObjectMeta: meta.ObjectMeta{Name: "library", Namespace: "ci"}, Spec: wf.WorkflowSpec{Templates: []wf.Template{relay, worker}}}
			document, err := json.Marshal(w)
			compositionOK(t, err)
			view := prepareDeadlineDocument(t, document, library).View()
			checkTaintAdmission(t, view, "consumer", "input from a secret step")
			checkTaintAdmission(t, view, "library/worker", "input from a secret step")
		})
	}
}

func TestHoldSecretChannelsComposeAtAdmission(t *testing.T) {
	w := secretTaintWorkflow("tasks")
	producer, relay := &w.Spec.Templates[0], &w.Spec.Templates[1]
	producer.Outputs.Parameters = []wf.Parameter{{Name: "data", ValueFrom: &wf.ValueFrom{Path: "/tmp/data"}}}
	relay.Inputs.Parameters = []wf.Parameter{{Name: "data"}}
	taintConsumerArguments(w).Parameters = []wf.Parameter{{Name: "data", Value: wf.AnyStringPtr("{{tasks.produce.outputs.parameters.data}}")}}
	// Keep the parameter/volume/artifact lineage observable without the
	// independent cross-run storage refusal masking it.
	w.Spec.VolumeClaimTemplates = perRunVolumeTaintWorkflow("tasks").Spec.VolumeClaimTemplates
	relay.Container.VolumeMounts = []core.VolumeMount{{Name: "shared", MountPath: "/shared"}}
	reader := *relay.DeepCopy()
	reader.Name, reader.Inputs.Parameters = "reader", nil
	reader.Outputs.Artifacts = []wf.Artifact{{Name: "data", Path: "/tmp/data"}}
	final := *fixtureWorkflow("container").Spec.Templates[0].DeepCopy()
	final.Name = "final"
	final.Inputs.Artifacts = []wf.Artifact{{Name: "data", Path: "/inputs/data"}}
	w.Spec.Templates[2].DAG.Tasks = append(w.Spec.Templates[2].DAG.Tasks,
		wf.DAGTask{Name: "reader", Template: "reader", Dependencies: []string{"consume"}},
		wf.DAGTask{Name: "final", Template: "final", Dependencies: []string{"reader"}, Arguments: wf.Arguments{Artifacts: []wf.Artifact{{Name: "data", From: "{{tasks.reader.outputs.artifacts.data}}"}}}},
	)
	w.Spec.Templates = append(w.Spec.Templates, reader, final)
	view := prepareDeadlineHold(t, w).View()
	for _, name := range []string{"consumer", "reader", "final"} {
		checkTaintAdmission(t, view, name, "input from a secret step")
	}
	// The same parameter/volume/artifact chain remains armable without secrets.
	w.Spec.Templates[0].Metadata.Annotations = nil
	w.Spec.Templates[0].Container.Command = []string{"true"}
	w.Spec.Templates[0].Container.Args = nil
	for _, entry := range prepareDeadlineHold(t, w).View().Plan.Entries {
		if !entry.HoldArmed {
			t.Fatal("public mixed-channel chain lost arming", entry)
		}
	}
}
