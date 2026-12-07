package main

import (
	"errors"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/publicerr"
)

func TestReleaseHTTPRefusalKeepsOwnerAndDropsPrivateURLParts(t *testing.T) {
	for _, tc := range []struct {
		status int
		owner  publicerr.Owner
	}{
		{403, publicerr.OwnerOperator}, {404, publicerr.OwnerOperator}, {422, publicerr.OwnerAuthor}, {503, publicerr.OwnerInfrastructure},
	} {
		e := publicerr.Classify(refused(tc.status, apiCall{method: "POST", address: "https://user:secret-SENTINEL@api.github.com/repos/oberthci/oberth/releases?access_token=secret-SENTINEL"}))
		if e.Owner() != tc.owner || strings.Contains(e.Error(), "SENTINEL") || !errors.Is(e, storeFailure) {
			t.Fatal("release refusal hid owner or exposed request credentials", e)
		}
	}
}

func TestReleaseCatchAllNeverPrintsRawNativeError(t *testing.T) {
	e := releaseDiagnostic(errors.New("unexpected-secret-SENTINEL"))
	if e.Owner() != publicerr.OwnerInvariant || e.Retryable() || strings.Contains(e.Error(), "SENTINEL") {
		t.Fatal("release bug retained a retry or raw detail", e)
	}
}
