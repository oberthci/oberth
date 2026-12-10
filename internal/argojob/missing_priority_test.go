package argojob

import (
	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/stepmodel"
	"strings"
	"testing"
)

func TestMissingPriorityNamesCauseAndKeepsInfrastructureOwner(t *testing.T) {
	for _, body := range []string{`no PriorityClass with name fast was found`, `priorityclasses.scheduling.k8s.io "fast" not found`} {
		d := diagnose(wf.NodeStatus{Type: wf.NodeTypePod, Phase: wf.NodeError, Message: `pods "step" is forbidden: ` + body}, nil, false, nil)
		if d.reason != `PriorityClass "fast" not found` || d.class != stepmodel.FailureInfrastructure || d.fact == nil || d.fact.ResourceName != "fast" {
			t.Fatalf("missing reference lost cause or infrastructure ownership: %+v", d)
		}
		if nativeCause(d.reason) != "" {
			t.Fatal("missing reference became a timing cause", d)
		}
		if !strings.Contains(d.detail, `PriorityClass "fast" not found`) {
			t.Fatal("known cause lost", d)
		}
	}
}

func TestMissingPriorityRejectsPolicyAndPrivateValues(t *testing.T) {
	for _, body := range []string{`violates PodSecurity "baseline:latest": no PriorityClass with name fast was found`, `no PriorityClass with name private was found: value=SENTINEL`, `no PriorityClass with name UPPER was found`, `no PriorityClass with name private..name was found`} {
		d := diagnose(wf.NodeStatus{Type: wf.NodeTypePod, Phase: wf.NodeError, Message: `pods "step" is forbidden: ` + body}, nil, false, nil)
		if strings.Contains(d.reason, "private") || d.reason != reasonPodRefused {
			t.Fatal("opaque message became named cause", d)
		}
	}
}
