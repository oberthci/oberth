package gitcache

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/gitport"
	"github.com/oberthci/oberth/internal/gitssh"
	"github.com/oberthci/oberth/internal/publicerr"
)

func TestForgeKeyDeniedDiffersFromUnreachable(t *testing.T) {
	for _, tc := range []struct{ diagnostic, reason string }{
		{gitssh.ReasonIdentityRefused, gitport.ForgeDeniedReason},
		{gitssh.ReasonUnanswered, gitssh.ReasonTransport},
		{gitssh.HostKeyMismatchReason, gitssh.HostKeyMismatchReason},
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

func TestRepositoryKeyRefreshRecordBindsFingerprint(t *testing.T) {
	for _, fingerprint := range []string{"", "SHA256:repository-public-key"} {
		t.Run(fingerprint, func(t *testing.T) {
			p := t.TempDir()
			now := time.Unix(2000000000, 0)
			c := &Cache{config: Config{Now: func() time.Time { return now }}}
			r := Remote{URL: "ssh://git@forge.oberth.ci/team/one", DefaultBranch: "refs/heads/main", RepositoryID: 1, IdentityFingerprint: fingerprint}
			if err := c.recordRefreshAt(p, r, now); err != nil {
				t.Fatal(err)
			}
			if !c.lastRefresh(p).Equal(now) || !c.trustedCache(p, r) {
				t.Fatal("completed refresh lost its time or forge binding")
			}
			rotated := r
			rotated.IdentityFingerprint = "SHA256:rotated"
			if c.trustedCache(p, rotated) {
				t.Fatal("key rotation reused persisted forge evidence")
			}
			identity := forgeIdentity(r)
			withoutFingerprint := identity[:strings.LastIndexByte(identity, '\x00')]
			data := now.Format(time.RFC3339Nano) + "\n" + withoutFingerprint
			if err := os.WriteFile(filepath.Join(p, "oberth-refreshed"), []byte(data), 0600); err != nil {
				t.Fatal(err)
			}
			if !c.lastRefresh(p).IsZero() || c.trustedCache(p, r) {
				t.Fatal("identity without a fingerprint field supplied completed evidence")
			}
		})
	}
}
