package assistpatch

import (
	"testing"

	"github.com/oberthci/oberth/internal/publicerr"
)

func TestSubmittedPatchMalformedHeaderKeepsReason(t *testing.T) {
	patch := "--- \"a/a\n+++ b/a\n@@ -1 +1 @@\n-before\n+after\n"
	_, err := ParseSubmission(t.Context(), patch)
	if err == nil || publicerr.Classify(err).Reason() != "invalid source patch" {
		t.Fatal("malformed-header refusal changed", err)
	}
}
