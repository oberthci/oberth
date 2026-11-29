package argoworkflow

import (
	"slices"
	"testing"

	"github.com/oberthci/oberth/internal/admissioncontract"
)

func TestIdentityGrantPrefersVerifiedOverWithheld(t *testing.T) {
	ordinary := clusterGrant("main", "identity", "identity")
	ordinary.Audience = "publisher"
	conditioned := ordinary
	conditioned.Step, conditioned.DefaultBranchOnly = "*", true
	conditioned.State, conditioned.WithheldReason = admissioncontract.StateUnknown, admissioncontract.CredentialWithheldReason
	assertIdentityGrantOrder(t, ordinary, conditioned)
}

func TestIdentityGrantPrefersConditionedOverOrdinary(t *testing.T) {
	for _, step := range []string{"main", "*"} {
		t.Run(step, func(t *testing.T) {
			conditioned := clusterGrant(step, "identity", "identity")
			conditioned.Audience, conditioned.DefaultBranchOnly = "publisher", true
			ordinary := conditioned
			ordinary.Step, ordinary.DefaultBranchOnly = "*", false
			if step == "*" {
				ordinary.Step = "main"
			}
			assertIdentityGrantOrder(t, conditioned, ordinary)
		})
	}
}

func assertIdentityGrantOrder(t *testing.T, want, other admissioncontract.GrantEvidence) {
	t.Helper()
	w := simpleWorkflow()
	r := requestFor(t, w)
	r.Grants = []admissioncontract.GrantEvidence{want, other}
	g := graph{request: r}
	n := node{template: &w.Spec.Templates[0]}
	for range 2 {
		if got := g.identityGrant(&n, "publisher"); got != want {
			t.Fatalf("identity grant priority lost: got %+v, want %+v", got, want)
		}
		slices.Reverse(g.request.Grants)
	}
}
