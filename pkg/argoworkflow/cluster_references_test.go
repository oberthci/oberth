package argoworkflow

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/oberthci/oberth/internal/publicerr"
	"strings"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/runtimeconfig"
	"github.com/oberthci/oberth/internal/sourcecontract"
	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

func TestAdmissionClassCarriers(t *testing.T) {
	for _, carrier := range []string{"workflow", "template", "unused", "template defaults", "controller defaults", "inline steps", "inline dag", "shared", "claim", "claim defaults"} {
		t.Run(carrier, func(t *testing.T) {
			r, policy, kind := classCarrier(t, carrier)
			hooks := identityHooks()
			reads := 0
			hooks.CheckReference = func(_ context.Context, ref admissioncontract.ClusterReference) error {
				reads++
				if ref.Kind != kind || ref.Name != "missing" || ref.Path == "" {
					t.Fatalf("wrong reference: %+v", ref)
				}
				return apierrors.NewNotFound(schema.GroupResource{Resource: "classes"}, ref.Name)
			}
			p, err := Prepare(t.Context(), r, policy, hooks)
			if p != nil || reads != 1 || err == nil || !strings.Contains(err.Error(), kind+" missing missing") {
				t.Fatalf("missing reference accepted or unnamed: reads=%d prepared=%v err=%v", reads, p != nil, err)
			}
		})
	}
}

func TestNativeParameterizedClassesRemainValid(t *testing.T) {
	w := simpleWorkflow()
	w.Spec.Arguments.Parameters = []wf.Parameter{{Name: "class", Value: wf.AnyStringPtr("installed")}}
	w.Spec.PodPriorityClassName = "{{workflow.parameters.class}}"
	w.Spec.Templates[0].PriorityClassName = "{{workflow.parameters.class}}"
	w.Spec.VolumeClaimTemplates = []core.PersistentVolumeClaim{{ObjectMeta: meta.ObjectMeta{Name: "data"}, Spec: core.PersistentVolumeClaimSpec{StorageClassName: new("{{workflow.parameters.class}}")}}}
	hooks := identityHooks()
	hooks.CheckReference = func(context.Context, admissioncontract.ClusterReference) error {
		t.Fatal("parameter expression was probed")
		return nil
	}
	p, err := Prepare(t.Context(), requestFor(t, w), Policy{}, hooks)
	if err != nil {
		t.Fatal(err)
	}
	if p.View().Workflow.Spec.PodPriorityClassName != w.Spec.PodPriorityClassName || *p.View().Workflow.Spec.VolumeClaimTemplates[0].Spec.StorageClassName != *w.Spec.VolumeClaimTemplates[0].Spec.StorageClassName {
		t.Fatal("native parameter expressions changed")
	}
}

func TestRepeatedClassesReadOnceAndEmptyStorageClassIsNative(t *testing.T) {
	w := simpleWorkflow()
	w.Spec.PodPriorityClassName = "installed"
	w.Spec.Templates[0].PriorityClassName = "installed"
	w.Spec.TemplateDefaults = &wf.Template{PriorityClassName: "installed"}
	w.Spec.VolumeClaimTemplates = []core.PersistentVolumeClaim{{ObjectMeta: meta.ObjectMeta{Name: "data"}, Spec: core.PersistentVolumeClaimSpec{StorageClassName: new("")}}}
	hooks := identityHooks()
	reads := 0
	hooks.CheckReference = func(_ context.Context, ref admissioncontract.ClusterReference) error {
		reads++
		if ref.Kind != "PriorityClass" || ref.Name != "installed" {
			t.Fatal(ref)
		}
		return nil
	}
	_, err := Prepare(t.Context(), requestFor(t, w), Policy{}, hooks)
	if err != nil || reads != 1 {
		t.Fatal(reads, err)
	}
}

func TestMissingClassReaderRequiresLiveEvidence(t *testing.T) {
	w := simpleWorkflow()
	w.Spec.PodPriorityClassName = "installed"
	hooks := identityHooks()
	hooks.CheckReference = nil
	_, err := Prepare(t.Context(), requestFor(t, w), Policy{}, hooks)
	requireCode(t, err, "live")
	r := requestFor(t, w)
	r.Mode = admissioncontract.ModeInspect
	r.IdentityRequest.Mode = r.Mode
	hooks.OfflineValidation = true
	p, err := Prepare(t.Context(), r, Policy{}, hooks)
	if err != nil || p == nil {
		t.Fatal(err)
	}
	found := false
	for _, f := range p.View().Findings {
		if f.Code == "live" {
			found = true
		}
	}
	if !found {
		raw, _ := json.Marshal(p.View().Findings)
		t.Fatal("offline class was silently verified", string(raw))
	}
}

func classCarrier(t *testing.T, carrier string) (admissioncontract.PrepareRequest, Policy, string) {
	t.Helper()
	w := simpleWorkflow()
	policy := Policy{}
	kind := applyClassCarrier(w, &policy, carrier)
	r := requestFor(t, w)
	if carrier == "controller defaults" || carrier == "claim defaults" {
		raw := []byte(`{"spec":{"podPriorityClassName":"missing"}}`)
		if carrier == "claim defaults" {
			raw = []byte(`{"spec":{"volumeClaimTemplates":[{"metadata":{"name":"data"},"spec":{"storageClassName":"missing"}}]}}`)
		}
		r.Defaults = runtimeconfig.WorkflowDefaultsSnapshot{WorkflowDefaults: raw, Digest: sourcecontract.Digest(raw)}
	}
	return r, policy, kind
}

func applyClassCarrier(w *wf.Workflow, policy *Policy, carrier string) string {
	kind := "PriorityClass"
	switch carrier {
	case "workflow":
		w.Spec.PodPriorityClassName = "missing"
	case "template":
		w.Spec.Templates[0].PriorityClassName = "missing"
	case "unused":
		leaf := w.Spec.Templates[0].DeepCopy()
		leaf.Name = "unused"
		leaf.PriorityClassName = "missing"
		w.Spec.Templates = append(w.Spec.Templates, *leaf)
	case "template defaults":
		w.Spec.TemplateDefaults = &wf.Template{PriorityClassName: "missing"}
	case "inline steps":
		leaf := w.Spec.Templates[0].DeepCopy()
		leaf.PriorityClassName = "missing"
		w.Spec.Templates[0] = wf.Template{Name: "main", Steps: []wf.ParallelSteps{{Steps: []wf.WorkflowStep{{Name: "work", Inline: leaf}}}}}
	case "inline dag":
		leaf := w.Spec.Templates[0].DeepCopy()
		leaf.PriorityClassName = "missing"
		w.Spec.Templates[0] = wf.Template{Name: "main", DAG: &wf.DAGTemplate{Tasks: []wf.DAGTask{{Name: "work", Inline: leaf}}}}
	case "shared":
		*w = *sharedConsumer("shared", "work")
		shared := sharedObject("shared")
		shared.Spec.Templates[0].PriorityClassName = "missing"
		policy.TemplateGetter = getterFor(map[string]*wf.WorkflowTemplate{"shared": shared})
	case "claim":
		kind = "StorageClass"
		w.Spec.VolumeClaimTemplates = []core.PersistentVolumeClaim{{ObjectMeta: meta.ObjectMeta{Name: "data"}, Spec: core.PersistentVolumeClaimSpec{StorageClassName: new("missing")}}}
	case "claim defaults":
		kind = "StorageClass"
	}
	return kind
}

func TestClassOperationalErrorIsNotAnAuthoredRefusal(t *testing.T) {
	w := simpleWorkflow()
	w.Spec.PodPriorityClassName = "installed"
	cause := apierrors.NewServiceUnavailable("cluster read unavailable")
	hooks := identityHooks()
	reads := 0
	hooks.CheckReference = func(context.Context, admissioncontract.ClusterReference) error { reads++; return cause }
	p, err := Prepare(t.Context(), requestFor(t, w), Policy{}, hooks)
	var authored *AdmissionError
	if p != nil || errors.As(err, &authored) || !errors.Is(err, cause) || publicerr.Classify(err).Code() != publicerr.Unavailable || reads != 1 {
		t.Fatal("operational failure reclassified or retried", p, err, reads)
	}
}
