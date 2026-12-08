package argojob

import (
	"github.com/oberthci/oberth/internal/stepmodel"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestFailureEvidenceRetainsRawText(t *testing.T) {
	for _, text := range []string{"password: |\n  SECRET_SENTINEL", "pass\u200bword=SECRET_SENTINEL", `{"pass\u0077ord": 847392613}`, "policy other-tenant-SENTINEL", "pass\x01word=SECRET_SENTINEL"} {
		if got := limitFailureEvidence(text); got != text {
			t.Fatalf("raw text changed: %q", got)
		}
	}
}

func TestFailureEvidenceSizeCap(t *testing.T) {
	for _, text := range []string{strings.Repeat("界", 100000), "policy refused\n" + strings.Repeat("x", 70000) + " token=private-value"} {
		got := limitFailureEvidence(text)
		if len(got) > failureEvidenceLimit || !utf8.ValidString(got) || !strings.HasSuffix(got, failureEvidenceClipped) {
			t.Fatalf("unbounded/invalid evidence: bytes=%d", len(got))
		}
	}
}

func TestFailureEvidenceFactsBoundAndDeduplicate(t *testing.T) {
	e := failureEvidence{}
	for i := 0; i < 100; i++ {
		fact := stepmodel.FailureFact{Kind: "Workflow", UID: strconv.Itoa(i), Reason: strings.Repeat("x", 1000)}
		e.fact(fact)
		e.fact(fact)
	}
	if len(e.facts) != 64 {
		t.Fatalf("unbounded or duplicated facts: %d", len(e.facts))
	}
	for i, fact := range e.facts {
		if fact.UID != strconv.Itoa(i) {
			t.Fatalf("duplicate or reordered object facts at %d: %s", i, fact.UID)
		}
		if len(fact.Reason) > 128 {
			t.Fatal("unbounded reason", len(fact.Reason))
		}
	}
}
