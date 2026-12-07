package argojob

import (
	"strings"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestPodPolicyOwnersRequireEvidenceBeforeRerun(t *testing.T) {
	for _, tc := range []struct {
		message, reason string
		class           stepmodel.FailureClass
	}{
		{`pods "" is forbidden: violates PodSecurity "baseline:latest": private-SENTINEL`, `PodSecurity "baseline:latest" refused`, stepmodel.FailureAuthor},
		{`pods "" is forbidden: User "private-SENTINEL" cannot create resource "pods"`, `Pod create permission denied`, stepmodel.FailureClass("operator")},
		{`pods "" is forbidden: exceeded quota: builds, requested: pods=11, used: pods=0, limited: pods=10`, `ResourceQuota "builds" exceeded`, stepmodel.FailureAuthor},
		{`pods "" is forbidden: exceeded quota: builds, requested: pods=1, used: pods=10, limited: pods=10`, `ResourceQuota "builds" exceeded`, stepmodel.FailureInfrastructure},
		{`pods "" is forbidden: exceeded quota: builds`, `ResourceQuota "builds" exceeded`, stepmodel.FailureClass("operator")},
	} {
		d := diagnose(wf.NodeStatus{Type: wf.NodeTypePod, Phase: wf.NodeError, Message: tc.message}, nil, false, nil)
		if d.reason != tc.reason || d.class != tc.class || strings.Contains(d.detail, "SENTINEL") {
			t.Fatal("wrong policy owner or unsafe native detail", d)
		}
	}
}
