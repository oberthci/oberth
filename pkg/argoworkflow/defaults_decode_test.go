package argoworkflow

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/pkg/argoworkflow/defaults"
	core "k8s.io/api/core/v1"
)

func decodeDriftWorkflow(kind string, fixed bool) *wf.Workflow {
	w := simpleWorkflow()
	w.Spec.TemplateDefaults = &wf.Template{Container: &core.Container{}}
	base, own := w.Spec.TemplateDefaults.Container, w.Spec.Templates[0].Container
	if kind == "mounts" {
		base.VolumeMounts = []core.VolumeMount{{Name: "cache", MountPath: "/cache"}, {Name: "work", MountPath: "/work"}}
		own.VolumeMounts = []core.VolumeMount{{Name: "seed", MountPath: "/seed", ReadOnly: true}, {Name: "work", MountPath: "/work", ReadOnly: true}}
		if fixed {
			own.VolumeMounts = slices.Insert(own.VolumeMounts, 1, base.VolumeMounts[0])
		}
		w.Spec.Volumes = []core.Volume{{Name: "cache", VolumeSource: core.VolumeSource{EmptyDir: &core.EmptyDirVolumeSource{}}}, {Name: "work", VolumeSource: core.VolumeSource{EmptyDir: &core.EmptyDirVolumeSource{}}}, {Name: "seed", VolumeSource: core.VolumeSource{EmptyDir: &core.EmptyDirVolumeSource{}}}}
	} else {
		base.Env = []core.EnvVar{{Name: "BASE", Value: "plain"}, {Name: "POD", ValueFrom: &core.EnvVarSource{FieldRef: &core.ObjectFieldSelector{FieldPath: "metadata.name"}}}}
		own.Env = []core.EnvVar{{Name: "FIRST", Value: "first"}, {Name: "POD", ValueFrom: &core.EnvVarSource{FieldRef: &core.ObjectFieldSelector{FieldPath: "metadata.name"}}}}
		if fixed {
			own.Env = slices.Insert(own.Env, 1, base.Env[0])
		}
	}
	return w
}

func TestDefaultsDecodeRefusesListDrift(t *testing.T) {
	for _, kind := range []string{"mounts", "env"} {
		for _, scope := range []string{"local", "inline", "shared"} {
			t.Run(kind+"/"+scope, func(t *testing.T) { checkDefaultsDecodeScope(t, kind, scope) })
		}
	}
}
func decodeDriftScope(kind, scope string) (*wf.Workflow, admissionFixture, string) {
	w := decodeDriftWorkflow(kind, false)
	p := submitPolicy()
	list := ".container.env"
	if kind == "mounts" {
		list = ".container.volumeMounts"
	}
	want := `spec.templates["main"]` + list
	if scope == "inline" {
		leaf := w.Spec.Templates[0].DeepCopy()
		leaf.Name = ""
		w.Spec.Templates[0] = wf.Template{Name: "main", DAG: &wf.DAGTemplate{Tasks: []wf.DAGTask{{Name: "leaf", Inline: leaf}}}}
		want = `spec.templates["main"].dag.tasks[leaf].inline` + list
	}
	if scope == "shared" {
		obj := sharedObject("shared")
		obj.Spec.Templates = w.Spec.Templates
		obj.Spec.Templates[0].Name = "work"
		original := w
		w = sharedConsumer("shared", "work")
		w.Spec.TemplateDefaults = original.Spec.TemplateDefaults
		w.Spec.Volumes = original.Spec.Volumes
		p.TemplateGetter = getterFor(map[string]*wf.WorkflowTemplate{"shared": obj})
		want = `templates[shared].templates["work"]` + list
	}

	return w, p, want
}
func checkDefaultsDecodeScope(t *testing.T, kind, scope string) {
	t.Helper()
	w, p, want := decodeDriftScope(kind, scope)
	before := w.DeepCopy()
	got, err := prepareFixture(t.Context(), requestFor(t, w), p, identityHooks())
	var admission *AdmissionError
	if got != nil || !errors.As(err, &admission) {
		t.Fatalf("unsafe defaults decode admitted: %v", err)
	}
	found := false
	for _, f := range admission.Findings {
		if f.Code == "defaults_decode" && f.Path == want && strings.Contains(f.Remedy, "inherited") {
			key := map[string]string{"mounts": "/cache", "env": "BASE"}[kind]
			if !strings.Contains(f.Remedy, key) {
				t.Fatal("missing inherited list key", f)
			}
			found = true
		}
	}
	if !found {
		t.Fatalf("missing template/list/fix refusal %q: %+v", want, admission)
	}
	if !reflect.DeepEqual(before, w) {
		t.Fatal("authored workflow mutated")
	}
}

func TestDefaultsDecodeAcceptsMatchingListsUnchanged(t *testing.T) {
	for _, kind := range []string{"mounts", "env"} {
		w := decodeDriftWorkflow(kind, true)
		got, err := prepareFixture(t.Context(), requestFor(t, w), submitPolicy(), identityHooks())
		if err != nil {
			t.Fatal(kind, err)
		}
		before, _ := json.Marshal(w.Spec.Templates[0].Container)
		after, _ := json.Marshal(got.View().Workflow.Spec.Templates[0].Container)
		if string(before) != string(after) {
			t.Fatalf("%s: safe authored lists changed", kind)
		}
	}
}

func TestDefaultsDecodeChecksEveryTemplateList(t *testing.T) {
	for _, kind := range []string{"ports", "sidecars", "volumes", "parameters", "initContainers", "script", "containerSet"} {
		t.Run(kind, func(t *testing.T) {
			base, own, path := decodeDriftLists(kind)
			effective, err := defaults.Template(base, own)
			if err != nil {
				t.Fatal(err)
			}
			g := newGraph(t.Context(), &wf.Workflow{Spec: wf.WorkflowSpec{TemplateDefaults: base}}, admissioncontract.PrepareRequest{}, Policy{})
			g.checkDefaultsDecode(own, effective, "spec.templates[main]")
			// Container-set lists are atomic: authored entries replace the default list.
			if kind == "containerSet" {
				if len(g.findings) != 0 {
					t.Fatal("atomic list replacement refused", g.findings)
				}
				return
			}
			key := "cache"
			if kind == "ports" {
				key = "80"
			} else if kind == "script" {
				key = "BASE"
			}
			if len(g.findings) != 1 || g.findings[0].Code != "defaults_decode" || g.findings[0].Path != path || !strings.Contains(g.findings[0].Remedy, key) {
				t.Fatalf("%s drift missed: %+v", kind, g.findings)
			}
		})
	}
}
func decodeDriftLists(kind string) (*wf.Template, *wf.Template, string) {
	base, own := &wf.Template{Name: "main", Container: &core.Container{}}, &wf.Template{Name: "main", Container: &core.Container{}}
	path := "spec.templates[main]"
	switch kind {
	case "ports":
		base.Container.Ports = []core.ContainerPort{{ContainerPort: 80}, {ContainerPort: 81}}
		own.Container.Ports = []core.ContainerPort{{ContainerPort: 90}, {ContainerPort: 81, HostPort: 8081}}
		path += ".container.ports"
	case "sidecars", "initContainers":
		b := []wf.UserContainer{{Container: core.Container{Name: "cache", Image: "image"}}, {Container: core.Container{Name: "work", Image: "image"}}}
		a := []wf.UserContainer{{Container: core.Container{Name: "seed", Image: "image"}}, {Container: core.Container{Name: "work", Image: "image", WorkingDir: "/different"}}}
		if kind == "sidecars" {
			base.Sidecars = b
			own.Sidecars = a
		} else {
			base.InitContainers = b
			own.InitContainers = a
		}
		path += "." + kind
	case "volumes":
		base.Volumes = []core.Volume{{Name: "cache", VolumeSource: core.VolumeSource{EmptyDir: &core.EmptyDirVolumeSource{}}}, {Name: "work", VolumeSource: core.VolumeSource{EmptyDir: &core.EmptyDirVolumeSource{}}}}
		own.Volumes = []core.Volume{{Name: "seed", VolumeSource: core.VolumeSource{EmptyDir: &core.EmptyDirVolumeSource{}}}, {Name: "work", VolumeSource: core.VolumeSource{EmptyDir: &core.EmptyDirVolumeSource{Medium: core.StorageMediumMemory}}}}
		path += ".volumes"
	case "parameters":
		base.Inputs.Parameters = []wf.Parameter{{Name: "cache"}, {Name: "work"}}
		own.Inputs.Parameters = []wf.Parameter{{Name: "seed"}, {Name: "work", Value: wf.AnyStringPtr("authored")}}
		path += ".inputs.parameters"
	case "script":
		w := decodeDriftWorkflow("env", false)
		base.Script = &wf.ScriptTemplate{Container: *w.Spec.TemplateDefaults.Container}
		base.Container = nil
		own.Script = &wf.ScriptTemplate{Container: *w.Spec.Templates[0].Container}
		own.Container = nil
		path += ".script.env"
	case "containerSet":
		base.ContainerSet = &wf.ContainerSetTemplate{Containers: []wf.ContainerNode{{Container: core.Container{Name: "cache", Image: "image"}}, {Container: core.Container{Name: "work", Image: "image"}}}}
		base.Container = nil
		own.ContainerSet = &wf.ContainerSetTemplate{Containers: []wf.ContainerNode{{Container: core.Container{Name: "seed", Image: "image"}}, {Container: core.Container{Name: "work", Image: "image", WorkingDir: "/different"}}}}
		own.Container = nil
		path += ".containerSet.containers"
	}

	return base, own, path
}

func TestDefaultsDecodeChecksInspectionBeforeHooks(t *testing.T) {
	w := decodeDriftWorkflow("env", false)
	r := requestFor(t, w)
	r.Mode = admissioncontract.ModeInspect
	r.IdentityRequest.Mode = r.Mode
	hooks := identityHooks()
	hooks.VerifyIdentities = func(context.Context, admissioncontract.IdentityRequest) (admissioncontract.IdentityEvidence, error) {
		t.Fatal("unsafe inspection reached identity hook")
		return admissioncontract.IdentityEvidence{}, nil
	}
	p, err := prepareFixture(t.Context(), r, submitPolicy(), hooks)
	if p != nil {
		t.Fatal("unsafe inspection sealed")
	}
	requireCode(t, err, "defaults_decode")
}
func TestDefaultsDecodeChecksFinalTransformation(t *testing.T) {
	w := decodeDriftWorkflow("env", true)
	hooks := identityHooks()
	hooks.TransformNative = func(_ context.Context, w *wf.Workflow, _ admissioncontract.TransformInput) error {
		w.Spec.Templates[0].Container.Env = slices.Delete(w.Spec.Templates[0].Container.Env, 1, 2)
		return nil
	}
	p, err := prepareFixture(t.Context(), requestFor(t, w), submitPolicy(), hooks)
	if p != nil {
		t.Fatal("unsafe transformed spec sealed")
	}
	requireCode(t, err, "defaults_decode")
}

// The controller drops a default that resolves to an empty value, so the
// authored entry at its index shows through.
func TestDefaultsDecodeReplaysWorkflowParameters(t *testing.T) {
	for value, refused := range map[string]bool{"": true, "set": false} {
		w := simpleWorkflow()
		w.Spec.Arguments.Parameters = []wf.Parameter{{Name: "flag", Value: wf.AnyStringPtr(value)}}
		w.Spec.TemplateDefaults = &wf.Template{Container: &core.Container{Env: []core.EnvVar{{Name: "SKIP", Value: "{{ workflow.parameters.flag }}"}, {Name: "MODE", Value: "default"}}}}
		w.Spec.Templates[0].Container.Env = []core.EnvVar{{Name: "OWN", Value: "own"}, {Name: "MODE", Value: "authored"}}
		_, err := prepareFixture(t.Context(), requestFor(t, w), submitPolicy(), identityHooks())
		if !refused {
			if err != nil {
				t.Fatal(err)
			}
			continue
		}
		requireCode(t, err, "defaults_decode")
	}
}

// Run under the race detector: admissions share the native library's state.
func TestDefaultsDecodeConcurrentAdmissions(t *testing.T) {
	var all sync.WaitGroup
	for range 16 {
		all.Go(func() {
			w := simpleWorkflow()
			w.Spec.Arguments.Parameters = []wf.Parameter{{Name: "flag", Value: wf.AnyStringPtr("set")}}
			w.Spec.TemplateDefaults = &wf.Template{Container: &core.Container{Env: []core.EnvVar{{Name: "MODE", Value: "{{workflow.parameters.flag}}"}}}}
			if _, err := prepareFixture(t.Context(), requestFor(t, w), submitPolicy(), identityHooks()); err != nil {
				t.Error(err)
			}
		})
	}
	all.Wait()
}

// Expressions in the defaults are evaluated once, not once per template.
func TestDefaultsDecodeEvaluatesDefaultsOnce(t *testing.T) {
	w := simpleWorkflow()
	w.Spec.TemplateDefaults = &wf.Template{Container: &core.Container{Env: []core.EnvVar{{Name: "ID", Value: "{{=sprig.uuidv4()}}"}}}}
	g := newGraph(t.Context(), w, requestFor(t, w), Policy{})
	first, err := g.controllerBase()
	if err != nil {
		t.Fatal(err)
	}
	second, err := g.controllerBase()
	if err != nil || first.Container.Env[0].Value != second.Container.Env[0].Value || strings.Contains(first.Container.Env[0].Value, "{{") {
		t.Fatal("defaults evaluated again", first.Container.Env, second, err)
	}
}
