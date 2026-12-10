package argoworkflow

import (
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	core "k8s.io/api/core/v1"
)

func TestHoldArtifactSecretProducerIntent(t *testing.T) {
	for _, route := range []string{"env", "envFrom", "volume", "projection", "workflow volume", "input artifact", "output artifact", "archive", "init env", "sidecar env", "declared secret", "identity", "argument selector"} {
		for _, chain := range []string{"direct", "transitive"} {
			t.Run(route+"/"+chain, func(t *testing.T) {
				checkArtifactProducerTaint(t, artifactProducerWorkflow(route, chain == "transitive"))
			})
		}
	}
}

func checkArtifactProducerTaint(t *testing.T, w *wf.Workflow) {
	t.Helper()
	plan := holdPlanFor(t, w, requestFor(t, w), Policy{})
	for _, entry := range plan.Entries {
		if (entry.HoldEligible && entry.HoldPatchOnly == "") || !entry.SecretRoute {
			t.Fatal("secret-derived artifact escaped the hold guard", entry)
		}
		if entry.Template != "producer" && (len(entry.HoldRefusal) > 40 || entry.UnarmedReason() == "not armed: ineligible template") {
			t.Fatal("artifact taint lost its short reason", entry)
		}
	}
	if len(plan.Entries) != len(w.Spec.Templates)-1 {
		t.Fatal("artifact chain missing from plan", plan)
	}
}

func artifactProducerWorkflow(route string, transitive bool) *wf.Workflow {
	w := sourceWorkflow()
	selector := &core.SecretKeySelector{LocalObjectReference: core.LocalObjectReference{Name: "private"}, Key: "key"}
	switch route {
	case "declared secret":
		declareSecretPaths(&w.Spec.Templates[0], "tools/key")
	case "identity":
		w, _ = tokenWorkflow()
	case "argument selector":
		w.Spec.Templates[0].Inputs.Artifacts = append(w.Spec.Templates[0].Inputs.Artifacts, wf.Artifact{Name: "data", Path: "/inputs/data"})
	default:
		holdSecretRoute(w, selector, route)
	}
	producer := &w.Spec.Templates[0]
	producer.Name = "producer"
	producer.Outputs.Artifacts = append(producer.Outputs.Artifacts, wf.Artifact{Name: "built", Path: "/tmp/built"})
	group := wf.Template{Name: "group", DAG: &wf.DAGTemplate{Tasks: []wf.DAGTask{{Name: "produce", Template: "producer"}}}}
	if route == "argument selector" {
		group.DAG.Tasks[0].Arguments.Artifacts = []wf.Artifact{{Name: "data", ArtifactLocation: wf.ArtifactLocation{S3: &wf.S3Artifact{S3Bucket: wf.S3Bucket{AccessKeySecret: selector}}}}}
	}
	previous := "produce"
	for _, name := range []string{"relay", "consume"} {
		if name == "relay" && !transitive {
			continue
		}
		leaf := sourceWorkflow().Spec.Templates[0]
		leaf.Name = name
		leaf.Inputs.Artifacts = append(leaf.Inputs.Artifacts, wf.Artifact{Name: "data", Path: "/inputs/data"})
		leaf.Outputs.Artifacts = []wf.Artifact{{Name: "built", Path: "/tmp/built"}}
		w.Spec.Templates = append(w.Spec.Templates, leaf)
		group.DAG.Tasks = append(group.DAG.Tasks, wf.DAGTask{Name: name, Template: name, Dependencies: []string{previous}, Arguments: wf.Arguments{Artifacts: []wf.Artifact{{Name: "data", From: "{{tasks." + previous + ".outputs.artifacts.built}}"}}}})
		previous = name
	}
	w.Spec.Templates = append(w.Spec.Templates, group)
	w.Spec.Entrypoint = "group"
	return w
}

func TestHoldArtifactUnknownInputTaintsGeneratedOutputs(t *testing.T) {
	w := artifactProducerWorkflow("env", true)
	group := &w.Spec.Templates[len(w.Spec.Templates)-1]
	group.DAG.Tasks[1].Arguments.Artifacts[0].From = "{{=tasks['produce'].outputs.artifacts.built}}"
	plan := holdPlanFor(t, w, requestFor(t, w), Policy{})
	for _, entry := range plan.Entries {
		if entry.HoldEligible && entry.Template != "producer" {
			t.Fatal("unresolved secret lineage escaped through a generated output", entry)
		}
	}
}

func TestHoldArtifactInitContainerCannotWriteDuringHold(t *testing.T) {
	for _, mirror := range []bool{false, true} {
		w := sourceWorkflow()
		leaf := &w.Spec.Templates[0]
		leaf.Inputs.Artifacts = append(leaf.Inputs.Artifacts, wf.Artifact{Name: "data", Path: "/inputs/data", ArtifactLocation: wf.ArtifactLocation{Raw: &wf.RawArtifact{Data: "input"}}})
		leaf.InitContainers = []wf.UserContainer{{MirrorVolumeMounts: new(mirror), Container: core.Container{VolumeMounts: []core.VolumeMount{{Name: "setup", MountPath: "/inputs/data"}}}}}
		entry := holdPlanFor(t, w, requestFor(t, w), Policy{}).Entries[0]
		if !entry.HoldEligible {
			t.Fatal("exited init container prevented arming", entry)
		}
		leaf.Sidecars, leaf.InitContainers = leaf.InitContainers, nil
		if holdPlanFor(t, w, requestFor(t, w), Policy{}).Entries[0].HoldEligible {
			t.Fatal("running sidecar can write a held input")
		}
	}
}

func TestHoldArtifactRestartableInitIsolation(t *testing.T) {
	for _, access := range []string{"mirror", "mount", "remount"} {
		w := sourceWorkflow()
		leaf := &w.Spec.Templates[0]
		leaf.Inputs.Artifacts = append(leaf.Inputs.Artifacts, wf.Artifact{Name: "data", Path: "/inputs/data", ArtifactLocation: wf.ArtifactLocation{Raw: &wf.RawArtifact{Data: "input"}}})
		sidecar := wf.UserContainer{Container: core.Container{RestartPolicy: new(core.ContainerRestartPolicyAlways)}}
		switch access {
		case "mirror":
			sidecar.MirrorVolumeMounts = new(true)
		case "mount":
			sidecar.VolumeMounts = []core.VolumeMount{{Name: "work", MountPath: "/inputs/data"}}
		case "remount":
			sidecar.SecurityContext = &core.SecurityContext{Capabilities: &core.Capabilities{Add: []core.Capability{"SYS_ADMIN"}}}
		}
		leaf.InitContainers = []wf.UserContainer{sidecar}
		if holdPlanFor(t, w, requestFor(t, w), Policy{}).Entries[0].HoldEligible != (access == "mirror") {
			t.Fatal("restartable init needs a private artifact mount", access)
		}
	}
}
