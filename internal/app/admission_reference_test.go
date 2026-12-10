package app_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/pkg/argoworkflow"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

func TestGateRefusesMissingClassAndUnknownFeatureBeforeCreate(t *testing.T) {
	for _, kind := range []string{"class", "feature"} {
		t.Run(kind, func(t *testing.T) {
			assertGateReferenceRefusal(t, kind)
		})
	}
}

func assertGateReferenceRefusal(t *testing.T, kind string) {
	t.Helper()
	f := newFixture(t)
	w := workflow()
	want := "PriorityClass missing-priority missing"
	if kind == "class" {
		w.Spec.PodPriorityClassName = "missing-priority"
	} else {
		w.Annotations = map[string]string{"oberth.ci/future": "true"}
		want = "needs a newer server"
	}
	f.setDocument(w)
	reads := 0
	f.native.Hook.CheckReference = func(_ context.Context, ref admissioncontract.ClusterReference) error {
		reads++
		return apierrors.NewNotFound(schema.GroupResource{Group: "scheduling.k8s.io", Resource: "priorityclasses"}, ref.Name)
	}
	s := f.new(t)
	r := receive()
	r.Source = f.source
	_, err := s.Gate(t.Context(), r)
	var authored *argoworkflow.AdmissionError
	if !errors.As(err, &authored) || !strings.Contains(err.Error(), want) {
		t.Fatal("gate lost admission diagnosis", err)
	}
	if f.creates.Load() != 0 {
		t.Fatal("refused input created native work")
	}
	if _, ok := f.runs.Admission("r1"); ok {
		t.Fatal("refused input was accepted")
	}
	expected := 0
	if kind == "class" {
		expected = 1
	}
	if reads != expected {
		t.Fatal("gate retried or read beyond feature refusal", reads)
	}
}
