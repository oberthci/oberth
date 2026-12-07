package gitcache_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/publicerr"
)

func TestPublicationPolicyNamesOwnedRefWithoutNativeValues(t *testing.T) {
	p := newPublishFixture(t)
	hook := filepath.Join(p.f.Bare, "hooks", "pre-receive")
	if err := os.WriteFile(hook, []byte("#!/bin/sh\necho secret-SENTINEL >&2\nexit 1\n"), 0700); err != nil {
		t.Fatal(err)
	}
	_, err := p.cache.Publish(t.Context(), p.intent)
	diagnosed := publicerr.Classify(err)
	if diagnosed == nil || diagnosed.Owner() != publicerr.OwnerOperator || diagnosed.Retryable() || !strings.Contains(diagnosed.Detail, p.intent.Ref) || strings.Contains(err.Error()+diagnosed.Detail, "SENTINEL") {
		t.Fatal("publication lost owned ref or policy owner", err, diagnosed)
	}
}
