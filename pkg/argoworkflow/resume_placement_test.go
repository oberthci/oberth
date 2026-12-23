package argoworkflow

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/oberthci/oberth/internal/admissioncontract"
	core "k8s.io/api/core/v1"
)

func TestResumeIgnoresOnlyServerPlacement(t *testing.T) {
	hooks := identityHooks()
	hooks.PlacementNodes = func() []*core.Node { return []*core.Node{placementNode("node-a", "10", "16Gi")} }
	old, err := prepareFixture(t.Context(), requestFor(t, placementWorkflow()), submitPolicy(), hooks)
	if err != nil {
		t.Fatal(err)
	}
	a := old.View()
	for _, patch := range []string{"", `{"affinity":{"nodeAffinity":{}}}`} {
		b := a.Clone()
		b.Workflow.Spec.PodSpecPatch = patch
		before := a.Clone()
		if ExecutionDifference(a, b) != "" || ExecutionDifference(b, a) != "" || !reflect.DeepEqual(a, before) {
			t.Fatal("placement changed authored execution or mutated the seal")
		}
	}
	withDelivery := a.Clone()
	withDelivery.Workflow.Spec.PodSpecPatch = `{"affinity":{"nodeAffinity":{}},"volumes":[{"name":"token"}]}`
	withoutPlacement := withDelivery.Clone()
	withoutPlacement.Workflow.Spec.PodSpecPatch = `{"volumes":[{"name":"token"}]}`
	if ExecutionDifference(withDelivery, withoutPlacement) != "" {
		t.Fatal("unchanged delivery input prevented placement-only change")
	}
	for _, change := range []string{"delivery", "workflow affinity", "template affinity", "invalid patch"} {
		t.Run(change, func(t *testing.T) {
			checkResumePlacementInput(t, a, change)
		})
	}
}

func checkResumePlacementInput(t *testing.T, a admissioncontract.PreparedView, change string) {
	t.Helper()

	b := a.Clone()
	switch change {
	case "delivery":
		var patch map[string]json.RawMessage
		if err := json.Unmarshal([]byte(b.Workflow.Spec.PodSpecPatch), &patch); err != nil {
			t.Fatal(err)
		}
		patch["volumes"] = json.RawMessage(`[{"name":"changed"}]`)
		raw, err := json.Marshal(patch)
		if err != nil {
			t.Fatal(err)
		}
		b.Workflow.Spec.PodSpecPatch = string(raw)
	case "workflow affinity":
		b.Workflow.Spec.Affinity = &core.Affinity{PodAntiAffinity: &core.PodAntiAffinity{}}
	case "template affinity":
		b.Workflow.Spec.Templates[0].Affinity = &core.Affinity{PodAntiAffinity: &core.PodAntiAffinity{}}
	case "invalid patch":
		b.Workflow.Spec.PodSpecPatch = "{"
	}
	if ExecutionDifference(a, b) == "" {
		t.Fatal("comparison ignored an input beyond server placement", change)
	}
}
