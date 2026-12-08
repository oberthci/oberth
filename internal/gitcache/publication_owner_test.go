package gitcache_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/publicerr"
)

func TestPublicationPolicyKeepsReleasedRefusal(t *testing.T) {
	p := newPublishFixture(t)
	hook := filepath.Join(p.f.Bare, "hooks", "pre-receive")
	if err := os.WriteFile(hook, []byte("#!/bin/sh\necho secret-SENTINEL >&2\nexit 1\n"), 0700); err != nil {
		t.Fatal(err)
	}
	_, err := p.cache.Publish(t.Context(), p.intent)
	diagnosed := publicerr.Classify(err)
	if diagnosed == nil || diagnosed.Code() != publicerr.InvalidInput || diagnosed.Owner() != publicerr.OwnerAuthor || diagnosed.Retryable() || diagnosed.Reason() != "upstream refused push" || diagnosed.Remedy() != "Correct the upstream refusal and try the push again." || !strings.Contains(err.Error(), "upstream refused push") || !strings.Contains(err.Error(), p.intent.Ref) || strings.Contains(err.Error()+diagnosed.Detail, "SENTINEL") {
		t.Fatal("publication lost released refusal", err, diagnosed)
	}
}
