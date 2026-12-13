package argoworkflow

import (
	"context"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/admissioncontract"
)

func TestSecretPresenceRemedyPreservesGrant(t *testing.T) {
	for _, which := range []string{"default-only", "wildcard", "mixed"} {
		t.Run(which, func(t *testing.T) { checkPresenceRemedy(t, which) })
	}
}

func checkPresenceRemedy(t *testing.T, which string) {
	t.Helper()
	w := twoSecretSteps()
	grant := clusterGrant("sign", "secret", "team/signing")
	suffix := "--step 'sign' 'team/signing' < <value-file>"
	switch which {
	case "default-only":
		grant.DefaultBranchOnly = true
		suffix = "--step 'sign' --default-branch-only 'team/signing' < <value-file>"
	case "wildcard":
		grant.Step = "*"
		suffix = "--step '*' 'team/signing' < <value-file>"
	}
	r := requestFor(t, w)
	r.Grants = []admissioncontract.GrantEvidence{grant}
	if which == "mixed" {
		sibling := grant
		sibling.Path, sibling.DefaultBranchOnly = "team/conditioned", true
		r.Grants = append(r.Grants, sibling)
		declareSecretPaths(w.GetTemplateByName("sign"), grant.Path+","+sibling.Path)
	}
	p := Policy{SecretPresent: func(_ context.Context, probe admissioncontract.GrantEvidence) (bool, error) {
		if probe.DefaultBranchOnly != (which != "wildcard") {
			t.Fatal("presence probed the wrong execution tier")
		}
		return false, nil
	}}
	g := newGraph(t.Context(), w, r, p)
	g.build()
	g.selectSecretGrants()
	_ = g.checkSecretPresence(t.Context())
	want := "oberth secret put --repo 'forge/org/repo' --file '.oberth/build.yaml' " + suffix
	for _, f := range g.findings {
		if strings.HasSuffix(f.Path, ".secrets[team/signing]") {
			if f.Command != want {
				t.Fatalf("repair changes the approved grant: %s; want %s", f.Command, want)
			}
			return
		}
	}
	t.Fatal("missing repair command")
}
