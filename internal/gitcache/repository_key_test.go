package gitcache

import (
	"errors"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/gitport"
	"github.com/oberthci/oberth/internal/gitssh"
	"github.com/oberthci/oberth/internal/publicerr"
)

func TestForgeKeyDeniedDiffersFromUnreachable(t *testing.T) {
	for _, tc := range []struct{ diagnostic, reason string }{
		{gitssh.ReasonIdentityRefused, gitport.ForgeDeniedReason},
		{gitssh.ReasonUnanswered, gitport.ForgeReason},
		{gitssh.HostKeyMismatchReason, gitport.ForgeReason},
	} {
		t.Run(tc.diagnostic, func(t *testing.T) {
			checkForgeKeyError(t, tc.diagnostic, tc.reason)
		})
	}
}

func checkForgeKeyError(t *testing.T, diagnostic, reason string) {
	t.Helper()
	const fingerprint = "SHA256:repository-public-key"
	var log strings.Builder
	c := &Cache{config: Config{Log: func(reason, detail string) { log.WriteString(reason + detail) }}}
	detail := &nativeDetail{}
	_, _ = detail.Write([]byte(diagnostic))
	r := Remote{IdentityFingerprint: fingerprint, repository: "origin/team/one"}
	err := c.commandFailure(command{remote: &r}, detail, errors.New("private native staging detail"))
	problem := publicerr.Classify(err)
	if problem.Reason() != reason {
		t.Fatalf("got %q want %q", problem.Reason(), reason)
	}
	if strings.Contains(problem.Error(), "private native") {
		t.Fatal("native details leaked to response")
	}
	if reason == gitport.ForgeDeniedReason {
		if !strings.Contains(err.Error(), fingerprint) || !strings.Contains(strings.Join(problem.Context, " "), fingerprint) || problem.Remedy() != gitport.ForgeDeniedRemedy {
			t.Fatal("denial lost public fingerprint or remedy", err)
		}
		late := c.lateForge(t.Context(), r, err)
		if publicerr.Classify(late).Reason() != gitport.ForgeDeniedReason {
			t.Fatal("head read lost denial", late)
		}
		if forgeSlow(err) {
			t.Fatal("denied key authorized stale evidence")
		}
	}
}

func TestRepositoryKeyFingerprintFencesForgeEvidence(t *testing.T) {
	before := Remote{URL: "ssh://git@forge.oberth.ci/team/one", DefaultBranch: "refs/heads/main", RepositoryID: 1, IdentityFingerprint: "SHA256:old"}
	after := before
	after.IdentityFingerprint = "SHA256:rotated"
	if proofIdentity(before) == proofIdentity(after) {
		t.Fatal("rotation kept in-memory forge evidence")
	}
	if forgeIdentity(before) == forgeIdentity(after) {
		t.Fatal("rotation kept persisted forge evidence")
	}
}
