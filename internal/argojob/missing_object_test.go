package argojob

import (
	"strings"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestMissingPodObjectsHaveBoundedReasonAndRemedy(t *testing.T) {
	if len(stepmodel.MissingObjectRemedy) > 120 {
		t.Fatal("missing-object remedy exceeds 120 characters")
	}
	for _, tc := range []struct{ body, reason string }{
		{`no PriorityClass with name fast was found`, `PriorityClass "fast" not found`},
		{`priorityclasses.scheduling.k8s.io "fast" not found`, `PriorityClass "fast" not found`},
		{`error looking up service account runs/build: serviceaccount "build" not found`, `ServiceAccount "build" not found`},
		{`configmaps "build" not found`, `ConfigMap "build" not found`},
		{`secret "build" not found`, `Secret "build" not found`},
		{`persistentvolumeclaims "build" not found`, `PVC "build" not found`},
		{`PriorityClass "` + strings.Repeat("a", 100) + `" not found`, `PriorityClass not found`},
	} {
		t.Run(tc.reason, func(t *testing.T) {
			n := wf.NodeStatus{Type: wf.NodeTypePod, Phase: wf.NodeError, Message: `pods "" is forbidden: ` + tc.body}
			d := diagnose(n, nil, false, nil)
			if d.fact == nil || !strings.Contains(d.detail, d.fact.ResourceName) {
				t.Fatal("detail lost the full referenced name", d)
			}
			if nativeCause(d.reason) != "" {
				t.Fatal("missing reference introduced a scheduling timing cause", d)
			}
			if d.reason != tc.reason || len(d.reason) > 40 || d.class != stepmodel.FailureOperator || !strings.Contains(d.detail, "Correct the workflow reference") || !strings.Contains(d.detail, "not found") {
				t.Fatalf("missing object not diagnosed: %+v", d)
			}
		})
	}
}

func TestMissingPodObjectParserDoesNotInterpretPolicyOrValues(t *testing.T) {
	for _, body := range []string{
		`violates PodSecurity "baseline:latest": secret "private" not found`,
		`User "controller" cannot create resource "pods": secrets "private" not found`,
		`secret "private" not found: value=SENTINEL`,
		`secret "private\nvalue=SENTINEL" not found`,
		`deployment "private" not found`,
		`secret "UPPERCASE" not found`,
		`secret "private..name" not found`,
	} {
		d := diagnose(wf.NodeStatus{Type: wf.NodeTypePod, Phase: wf.NodeError, Message: `pods "" is forbidden: ` + body}, nil, false, nil)
		if _, _, missing := stepmodel.MissingObject(d.fact); missing || strings.Contains(d.reason, "private") {
			t.Fatal("non-object refusal reinterpreted", d)
		}
	}
}
