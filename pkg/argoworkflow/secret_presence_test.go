package argoworkflow

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/admissioncontract"
)

func TestSecretPresenceUsesOnlyDeliveredGrantsOncePerAdmission(t *testing.T) {
	for _, which := range []string{"build", "release", "default-only", "present", "withheld", "undeclared", "other-repo", "without-grants", "store-error", "no-reader"} {
		t.Run(which, func(t *testing.T) { checkSecretPresenceCase(t, which) })
	}
}
func presenceCaseGrant(which string) admissioncontract.GrantEvidence {
	grant := clusterGrant("*", "secret", "team/signing")
	switch which {
	case "default-only":
		grant.DefaultBranchOnly = true
	case "withheld":
		grant.State = admissioncontract.StateUnknown
		grant.WithheldReason = admissioncontract.CredentialWithheldReason
	case "undeclared":
		grant.Path = "team/unused"
	case "other-repo":
		grant.Repository = "forge/other/repo"
	}
	return grant
}
func checkSecretPresenceCase(t *testing.T, which string) {
	t.Helper()
	w := twoSecretSteps()
	declareSecretPaths(w.GetTemplateByName("push"), "team/signing")
	r := requestFor(t, w)
	r.Grants = []admissioncontract.GrantEvidence{presenceCaseGrant(which)}
	if which == "without-grants" {
		r.Grants = nil
	}
	calls := 0
	p := Policy{Release: which == "release"}
	p.SecretPresent = func(_ context.Context, g admissioncontract.GrantEvidence) (bool, error) {
		calls++
		if g.DefaultBranchOnly != (which == "default-only") {
			t.Fatal("wrong account condition")
		}
		if which == "store-error" {
			return true, errors.New("fixture-private-provider-detail")
		}
		return which == "present", nil
	}
	if which == "no-reader" {
		p.SecretPresent = nil
	}
	skip := map[string]bool{"withheld": true, "undeclared": true, "other-repo": true, "without-grants": true}[which]
	for admission := 1; admission <= 2; admission++ {
		g := newGraph(t.Context(), w.DeepCopy(), r, p)
		g.build()
		g.selectSecretGrants()
		err := g.checkSecretPresence(t.Context())
		checkPresenceCaseResult(t, which, err, skip)
		want := admission
		if skip || which == "no-reader" {
			want = 0
		}
		if calls != want {
			t.Fatal("metadata lookup repeated or skipped", calls, want)
		}
	}
}
func checkPresenceResult(t *testing.T, err error, pass bool) {
	t.Helper()
	if (err == nil) != pass {
		t.Fatal("wrong admission result", err)
	}
	if err != nil && (!strings.Contains(err.Error(), "team/signing") || !strings.Contains(err.Error(), "oberth secret put") || strings.Contains(err.Error(), "fixture-private-provider-detail")) {
		t.Fatal("missing path/remedy or private detail", err)
	}
}

func checkPresenceCaseResult(t *testing.T, which string, err error, skip bool) {
	t.Helper()
	if which == "no-reader" {
		if err == nil || !strings.Contains(err.Error(), "Secret presence check failed.") || strings.Contains(err.Error(), "secret put") {
			t.Fatal("missing reader must refuse without prescribing a write", err)
		}
		return
	}
	checkPresenceResult(t, err, skip || which == "present" || which == "store-error")
}
