package argojob

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestFailureEvidenceRedactionAndSizeCap(t *testing.T) {
	for _, text := range []string{
		`token=private-value`, `{"password":"prefix\"private-value"}`, `password: "private-value with spaces"`, `{"api_key":"private-value"}`,
		`Authorization: Bearer private-value`, `Basic cHJpdmF0ZS12YWx1ZQ==`,
		`https://user:private-value@example.test/repo?signature=private-value`,
		"-----BEGIN RSA PRIVATE KEY-----\nprivate-value\n-----END RSA PRIVATE KEY-----",
		"-----BEGIN PRIVATE KEY-----\nprivate-value", `secret='private-value`,
		`ghp_privateValue123456789`, `github_pat_privateValue123456789`,
		`glpat-privateValue123456789`, `sk-privateValue123456789`,
	} {
		got := redactFailureEvidence(text)
		if strings.Contains(got, "private-value") || strings.Contains(got, "privateValue") || strings.Contains(got, "cHJpdmF0ZS12YWx1ZQ==") || !strings.Contains(got, "REDACTED") {
			t.Errorf("secret retained: %q", got)
		}
		if again := redactFailureEvidence(got); again != got {
			t.Errorf("redaction unstable: %q -> %q", got, again)
		}
	}

	if got := redactFailureEvidence("OOMKilled: memory cgroup exceeded\x1b[31m"); !strings.Contains(got, "OOMKilled: memory cgroup exceeded") || strings.Contains(got, "\x1b") {
		t.Fatal(got)
	}
}

func TestFailureEvidenceSizeCap(t *testing.T) {
	for _, text := range []string{strings.Repeat("界", 100000), "policy refused\n" + strings.Repeat("x", 70000) + " token=private-value"} {
		got := redactFailureEvidence(text)
		if len(got) > failureEvidenceLimit || !utf8.ValidString(got) || !strings.HasSuffix(got, failureEvidenceClipped) {
			t.Fatalf("unbounded/invalid evidence: bytes=%d", len(got))
		}
	}
}
