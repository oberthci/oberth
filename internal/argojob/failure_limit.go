package argojob

import (
	"strings"
	"unicode/utf8"
)

const failureEvidenceLimit = 8 << 10
const failureEvidenceClipped = "\n[evidence truncated]"

// Captured prose is retained for admins only. No matcher grants scoped access.
func limitFailureEvidence(text string) string {
	text = strings.ToValidUTF8(text, "�")
	if len(text) > failureEvidenceLimit {
		end := failureEvidenceLimit - len(failureEvidenceClipped)
		for !utf8.RuneStart(text[end]) {
			end--
		}
		text = text[:end] + failureEvidenceClipped
	}
	return text
}

// A source label occupies one record line even when native text contains newlines.
func failureSource(source string) string {
	return strings.NewReplacer("\n", " ", "\r", " ").Replace(limitFailureEvidence(source))
}
