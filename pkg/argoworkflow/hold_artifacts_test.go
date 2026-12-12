package argoworkflow

import (
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	core "k8s.io/api/core/v1"
)

func TestHoldMaterializedArtifacts(t *testing.T) {
	for _, location := range []wf.ArtifactLocation{
		{Raw: &wf.RawArtifact{Data: "build output"}},
		{HTTP: &wf.HTTPArtifact{URL: "https://example.test/build"}},
		{S3: &wf.S3Artifact{S3Bucket: wf.S3Bucket{Bucket: "builds"}, Key: "build"}},
		{}, // No linked producer proves where this materialized input came from.
	} {
		w := sourceWorkflow()
		leaf := &w.Spec.Templates[0]
		leaf.Inputs.Artifacts = append(leaf.Inputs.Artifacts, wf.Artifact{Name: "data", Path: "/inputs/data", ArtifactLocation: location})
		leaf.Outputs.Artifacts = []wf.Artifact{{Name: "result", Path: "/work/src/build/result"}}
		leaf.ArchiveLocation = &wf.ArtifactLocation{S3: &wf.S3Artifact{S3Bucket: wf.S3Bucket{Bucket: "outputs"}}}
		entry := holdPlanFor(t, w, requestFor(t, w), Policy{}).Entries[0]
		if entry.HoldEligible != (location.Raw != nil) {
			t.Fatal("unlinked storage input has unproven origin", entry)
		}
		if !entry.HoldEligible && entry.HoldRefusal != "input data: origin unknown" {
			t.Fatal("unlinked storage input lost its refusal", entry)
		}
		if got := HoldOutputExcludes(leaf, leaf.Container); got != `["build/result"]` {
			t.Fatal("artifact output entered patch scope", got)
		}
	}
}

func TestHoldArtifactUnsafeLayouts(t *testing.T) {
	for _, tc := range []struct {
		name, reason string
		change       func(*wf.Template)
	}{
		{"remount", "can remount", func(t *wf.Template) {
			t.Container.SecurityContext = &core.SecurityContext{Capabilities: &core.Capabilities{Add: []core.Capability{"SYS_ADMIN"}}}
		}},
		{"all capabilities", "can remount", func(t *wf.Template) {
			t.Container.SecurityContext = &core.SecurityContext{Capabilities: &core.Capabilities{Add: []core.Capability{"ALL"}}}
		}},
		{"optional", "optional mount", func(t *wf.Template) { t.Inputs.Artifacts[1].Optional = true }},
		{"relative", "path unresolved", func(t *wf.Template) { t.Inputs.Artifacts[1].Path = "data" }},
		{"source", "source overlap", func(t *wf.Template) { t.Inputs.Artifacts[1].Path = "/work/src/data" }},
		{"source parent", "source overlap", func(t *wf.Template) { t.Inputs.Artifacts[1].Path = "/work" }},
		{"helper", "helper overlap", func(t *wf.Template) { t.Inputs.Artifacts[1].Path = "/oberth-hold/data" }},
		{"native timing", "helper overlap", func(t *wf.Template) { t.Inputs.Artifacts[1].Path = "/oberth-hold-timing/native-start" }},
		{"volume", "mutable volume", func(t *wf.Template) {
			t.Container.VolumeMounts = []core.VolumeMount{{Name: "work", MountPath: "/inputs"}}
		}},
		{"mirror", "shared storage", func(t *wf.Template) {
			t.Volumes = []core.Volume{{Name: "cache", VolumeSource: core.VolumeSource{PersistentVolumeClaim: &core.PersistentVolumeClaimVolumeSource{ClaimName: "cache"}}}}
			t.Container.VolumeMounts = []core.VolumeMount{{Name: "cache", MountPath: "/cache"}}
			t.Sidecars = []wf.UserContainer{{MirrorVolumeMounts: new(true)}}
		}},
		{"input", "input overlap", func(t *wf.Template) {
			t.Inputs.Artifacts = append(t.Inputs.Artifacts, wf.Artifact{Name: "nested", Path: "/inputs/data/nested"})
		}},
		{"output", "output overlap", func(t *wf.Template) { t.Outputs.Artifacts = []wf.Artifact{{Name: "out", Path: "/inputs/data/out"}} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := sourceWorkflow()
			leaf := &w.Spec.Templates[0]
			leaf.Inputs.Artifacts = append(leaf.Inputs.Artifacts, wf.Artifact{Name: "data", Path: "/inputs/data", ArtifactLocation: wf.ArtifactLocation{Raw: &wf.RawArtifact{Data: "unchanged"}}})
			tc.change(leaf)
			entry := holdPlanFor(t, w, requestFor(t, w), Policy{}).Entries[0]
			want := "not armed: input data: " + tc.reason
			if tc.name == "mirror" {
				if !entry.HoldEligible || entry.HoldPatchOnly != "shared storage" || entry.HoldRefusal != "" {
					t.Fatal(entry)
				}
				return
			}
			if entry.HoldEligible || entry.UnarmedReason() != want {
				t.Fatal(entry)
			}
		})
	}
}

func TestHoldArtifactForwardedCredentials(t *testing.T) {
	for _, route := range []string{"input", "output", "archive", "unknown expression"} {
		t.Run(route, func(t *testing.T) {
			checkForwardedArtifactCredentials(t, route)
		})
	}
}

func TestHoldArtifactRemountCapabilitySpellings(t *testing.T) {
	for _, capability := range []core.Capability{"SYS_ADMIN", "ALL", "CAP_SYS_ADMIN", "CAP_ALL", "sys_admin", "all", "cap_sys_admin", "Cap_All"} {
		t.Run(string(capability), func(t *testing.T) {
			w := sourceWorkflow()
			leaf := &w.Spec.Templates[0]
			leaf.Inputs.Artifacts = append(leaf.Inputs.Artifacts, wf.Artifact{Name: "data", Path: "/inputs/data", ArtifactLocation: wf.ArtifactLocation{Raw: &wf.RawArtifact{Data: "input"}}})
			leaf.Container.SecurityContext = &core.SecurityContext{Capabilities: &core.Capabilities{Add: []core.Capability{capability}}}
			entry := holdPlanFor(t, w, requestFor(t, w), Policy{}).Entries[0]
			if entry.HoldEligible || entry.UnarmedReason() != "not armed: input data: can remount" {
				t.Fatal("remount capability escaped the hold guard", entry)
			}
		})
	}
	if holdCanRemount(&core.SecurityContext{Capabilities: &core.Capabilities{Add: []core.Capability{"CAP_NET_ADMIN"}}}) {
		t.Fatal("unrelated capability classified as remount access")
	}
}

func checkForwardedArtifactCredentials(t *testing.T, route string) {
	t.Helper()
	w := sourceWorkflow()
	leaf := &w.Spec.Templates[0]
	leaf.Inputs.Artifacts = append(leaf.Inputs.Artifacts, wf.Artifact{Name: "data", Path: "/inputs/data"})
	secret := wf.ArtifactLocation{S3: &wf.S3Artifact{S3Bucket: wf.S3Bucket{AccessKeySecret: &core.SecretKeySelector{LocalObjectReference: core.LocalObjectReference{Name: "private"}, Key: "key"}}}}
	producer := wf.Template{Name: "producer", Container: &core.Container{Command: []string{"true"}}, Outputs: wf.Outputs{Artifacts: []wf.Artifact{{Name: "built", Path: "/tmp/built"}}}}
	group := wf.Template{Name: "group", DAG: &wf.DAGTemplate{Tasks: []wf.DAGTask{{Name: "produce", Template: "producer"}, {Name: "consume", Template: "main", Arguments: wf.Arguments{Artifacts: []wf.Artifact{{Name: "data", From: "{{tasks.produce.outputs.artifacts.built}}"}}}}}}}
	switch route {
	case "input":
		group.Inputs.Artifacts = []wf.Artifact{{Name: "data", ArtifactLocation: secret}}
		group.DAG.Tasks[1].Arguments.Artifacts[0].From = "{{inputs.artifacts.data}}"
	case "output":
		producer.Outputs.Artifacts[0].ArtifactLocation = secret
	case "archive":
		producer.ArchiveLocation = &secret
	case "unknown expression":
		group.DAG.Tasks[1].Arguments.Artifacts[0].From = "{{=tasks['produce'].outputs.artifacts.built}}"
	}
	w.Spec.Entrypoint = "group"
	w.Spec.Templates = append(w.Spec.Templates, producer, group)
	plan := holdPlanFor(t, w, requestFor(t, w), Policy{})
	checkArtifactConsumerRefusal(t, plan, route)
}

func checkArtifactConsumerRefusal(t *testing.T, plan admissioncontract.Plan, route string) {
	t.Helper()
	var found bool
	for _, e := range plan.Entries {
		if e.Template != "main" {
			continue
		}
		found = true
		reason := "input data: reads a secret"
		if route == "unknown expression" {
			reason = "input data: origin unknown"
		}
		if e.HoldEligible || string(e.HoldRefusal) != reason || route != "unknown expression" && !e.SecretRoute {
			t.Fatal("forwarded credential route escaped eligibility", e)
		}
	}
	if !found {
		t.Fatal("consumer missing", plan)
	}
}
