package argojob_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/pkg/argoworkflow"
	"github.com/oberthci/oberth/pkg/argoworkflow/controllertest"
	core "k8s.io/api/core/v1"
)

func defaultsDecodeWorkflow(kind string, fixed bool) *wf.Workflow {
	w := fixtureWorkflow("container")
	w.Spec.TemplateDefaults = &wf.Template{Container: &core.Container{}}
	base, own := w.Spec.TemplateDefaults.Container, w.Spec.Templates[0].Container
	if kind == "mounts" {
		base.VolumeMounts = []core.VolumeMount{{Name: "cache", MountPath: "/cache"}, {Name: "work", MountPath: "/work"}}
		own.VolumeMounts = []core.VolumeMount{{Name: "seed", MountPath: "/seed", ReadOnly: true}, {Name: "work", MountPath: "/work", ReadOnly: true}}
		if fixed {
			own.VolumeMounts = slices.Insert(own.VolumeMounts, 1, base.VolumeMounts[0])
		}
		for _, name := range []string{"cache", "work", "seed"} {
			w.Spec.Volumes = append(w.Spec.Volumes, core.Volume{Name: name, VolumeSource: core.VolumeSource{EmptyDir: &core.EmptyDirVolumeSource{}}})
		}
	} else {
		base.Env = []core.EnvVar{{Name: "BASE", Value: "plain"}, {Name: "POD", ValueFrom: &core.EnvVarSource{FieldRef: &core.ObjectFieldSelector{FieldPath: "metadata.name"}}}}
		own.Env = []core.EnvVar{{Name: "FIRST", Value: "first"}, {Name: "POD", ValueFrom: &core.EnvVarSource{FieldRef: &core.ObjectFieldSelector{FieldPath: "metadata.name"}}}}
		if fixed {
			own.Env = slices.Insert(own.Env, 1, base.Env[0])
		}
	}
	return w
}

func TestDefaultsDecodeSubmissionAndNativePods(t *testing.T) {
	t.Parallel()
	// Cases stay serial: the native controller consumes their batch before Pod checks.
	directory := t.TempDir()
	for _, kind := range []string{"mounts", "env"} {
		checkDecodeSubmissionRefusal(t, kind)
		for _, mode := range []string{"unarmed", "explicit"} {
			writeDecodeSubmittedWorkflow(t, directory, kind, mode)
		}
	}
	command := holdControllerFixture.Command(t.Context(), t, "-test.count=1", "-test.timeout=120s", "-test.run=^TestOberthDefaultsDecodePods$", "-test.v")
	command.Env = append(command.Env, "OBERTH_DEFAULTS_DECODE_CASES="+directory)
	if raw, err := controllertest.Output(command); err != nil {
		t.Fatalf("native defaults decode: %v\n%s", err, raw)
	} else {
		t.Log(string(raw))
	}
	for _, kind := range []string{"mounts", "env"} {
		for _, mode := range []string{"unarmed", "explicit"} {
			checkDecodeNativePod(t, directory, kind, mode)
		}
	}
}
func checkDecodeSubmissionRefusal(t *testing.T, kind string) {
	t.Helper()
	rejected, err := tryPreparePodEvidenceWorkflow(t, "unarmed", defaultsDecodeWorkflow(kind, false))
	var refusal *argoworkflow.AdmissionError
	if rejected != nil || !errors.As(err, &refusal) {
		t.Fatalf("unsafe %s reached submit: %v", kind, err)
	}
	for _, f := range refusal.Findings {
		if f.Code == "defaults_decode" {
			return
		}
	}
	t.Fatal("wrong refusal", err)
}
func writeDecodeSubmittedWorkflow(t *testing.T, directory, kind, mode string) {
	t.Helper()
	p, err := tryPreparePodEvidenceWorkflow(t, mode, defaultsDecodeWorkflow(kind, true))
	compositionOK(t, err)
	if mode == "explicit" && (!p.View().Plan.Exact || !p.View().Plan.Entries[0].HoldArmed) {
		t.Fatal("safe defaults lost the armed hold", p.View().Plan)
	}
	f := &fake.Workflows{}
	e := newTestExecutor(t, argojob.Config{Workflows: f, Runs: memoryAdmission(t, p)})
	_, err = e.Create(t.Context(), p)
	compositionOK(t, err)
	if !reflect.DeepEqual(f.Object.Spec, p.View().Workflow.Spec) {
		t.Fatal("Create changed the sealed spec")
	}
	raw, err := json.Marshal(f.Object)
	compositionOK(t, err)
	compositionOK(t, os.WriteFile(filepath.Join(directory, kind+"-"+mode+".json"), raw, 0600))
}
func checkDecodeNativePod(t *testing.T, directory, kind, mode string) {
	t.Helper()
	var pods core.PodList
	readNativeJSON(t, filepath.Join(directory, kind+"-"+mode+".pods.json"), &pods)
	if len(pods.Items) != 1 {
		t.Fatal("wrong native Pod count", len(pods.Items))
	}
	i := slices.IndexFunc(pods.Items[0].Spec.Containers, func(c core.Container) bool { return c.Name == "main" })
	if i < 0 {
		t.Fatal("native main container missing")
	}
	main := pods.Items[0].Spec.Containers[i]
	if kind == "mounts" {
		checkDecodeNativeMounts(t, main)
	} else {
		checkDecodeNativeEnv(t, main)
	}
	if mode == "explicit" && !slices.ContainsFunc(main.Env, func(v core.EnvVar) bool { return v.Name == "OBERTH_HOLD_PROTOCOL" && v.Value == "3" }) {
		t.Fatal("native hold not armed")
	}
}
func checkDecodeNativeMounts(t *testing.T, main core.Container) {
	t.Helper()
	for _, name := range []string{"cache", "work", "seed"} {
		n := slices.IndexFunc(main.VolumeMounts, func(m core.VolumeMount) bool { return m.Name == name })
		if n < 0 || main.VolumeMounts[n].ReadOnly != (name != "cache") {
			t.Fatal("native mount differs from inspected access", main.VolumeMounts)
		}
	}
}
func checkDecodeNativeEnv(t *testing.T, main core.Container) {
	t.Helper()
	n := slices.IndexFunc(main.Env, func(v core.EnvVar) bool { return v.Name == "BASE" })
	if n < 0 || main.Env[n].Value != "plain" || main.Env[n].ValueFrom != nil {
		t.Fatal("native env retained another entry's source", main.Env)
	}
	n = slices.IndexFunc(main.Env, func(v core.EnvVar) bool { return v.Name == "POD" })
	if n < 0 || main.Env[n].Value != "" || main.Env[n].ValueFrom == nil || main.Env[n].ValueFrom.FieldRef == nil || main.Env[n].ValueFrom.FieldRef.FieldPath != "metadata.name" {
		t.Fatal("native env source lost", main.Env)
	}
}

func TestDefaultsDecodeFindingDoesNotPrintValues(t *testing.T) {
	w := defaultsDecodeWorkflow("env", false)
	w.Spec.Templates[0].Container.Env[1].ValueFrom = &core.EnvVarSource{SecretKeyRef: &core.SecretKeySelector{LocalObjectReference: core.LocalObjectReference{Name: "synthetic-secret"}, Key: "synthetic-key"}}
	_, err := tryPreparePodEvidenceWorkflow(t, "unarmed", w)
	if err == nil {
		t.Fatal("decode refusal absent")
	}
	var admission *argoworkflow.AdmissionError
	if !errors.As(err, &admission) {
		t.Fatal(err)
	}
	found := false
	for _, f := range admission.Findings {
		if f.Code == "defaults_decode" {
			found = true
			encoded, encodeErr := json.Marshal(f)
			compositionOK(t, encodeErr)
			if strings.Contains(string(encoded), "synthetic-secret") || strings.Contains(string(encoded), "synthetic-key") {
				t.Fatal("decode finding exposed a source value", f)
			}
		}
	}
	if !found {
		t.Fatal("secret-source drift was not independently refused", err)
	}
}
