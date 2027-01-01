package admissioncontract

import (
	"context"
	"encoding/json"
	"github.com/oberthci/oberth/internal/sourcecontract"
	core "k8s.io/api/core/v1"
	"reflect"
	"testing"
	"time"

	wfv1 "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
)

func TestHookSignatures(t *testing.T) {
	hooks := reflect.TypeFor[PrepareHooks]()
	cases := []struct {
		name      string
		signature reflect.Type
	}{
		{"HoldTTL", reflect.TypeFor[time.Duration]()},
		{"HoldNoticeTTL", reflect.TypeFor[time.Duration]()},
		{"CheckReference", reflect.TypeFor[func(context.Context, ClusterReference) error]()},
		{"SourceModes", reflect.TypeFor[func(context.Context, []string) map[string]uint32]()},
		{"TypicalCPU", reflect.TypeFor[func(context.Context, []string) map[string]float64]()},
		{"NodeAllocatable", reflect.TypeFor[func() core.ResourceList]()},
		{"PlacementNodes", reflect.TypeFor[func() []*core.Node]()},
		{"BoundVolume", reflect.TypeFor[func(context.Context, string) (*core.PersistentVolume, error)]()},
		{"OfflineValidation", reflect.TypeFor[bool]()},
		{"InspectTemplate", reflect.TypeFor[func(wfv1.Template)]()},
		{"LoginAudience", reflect.TypeFor[string]()},
		{"ReleaseFacts", reflect.TypeFor[func(context.Context) (ReleaseFacts, error)]()},
		{"PrepareSources", reflect.TypeFor[func(context.Context, []sourcecontract.Descriptor)]()},
		{"BindSource", reflect.TypeFor[func(context.Context, sourcecontract.Descriptor) (sourcecontract.Binding, error)]()},
		{"TransformNative", reflect.TypeFor[func(context.Context, *wfv1.Workflow, TransformInput) error]()},
		{"VerifyIdentities", reflect.TypeFor[func(context.Context, IdentityRequest) (IdentityEvidence, error)]()},
	}
	if hooks.NumField() != len(cases) {
		t.Fatalf("hook count = %d, want %d", hooks.NumField(), len(cases))
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			field, found := hooks.FieldByName(tc.name)
			if !found || field.Type != tc.signature || field.Tag != "" {
				t.Fatalf("hook = %v, want %s", field, tc.signature)
			}
		})
	}
}

func TestPreparedStateIsPrivate(t *testing.T) {
	if _, ok := any(new(PreparedAdmission)).(json.Unmarshaler); ok {
		t.Fatal("wire JSON can construct private prepared state")
	}
	typ := reflect.TypeFor[PreparedAdmission]()
	for i := range typ.NumField() {
		if typ.Field(i).IsExported() {
			t.Errorf("prepared state exposes field %s", typ.Field(i).Name)
		}
	}
}
