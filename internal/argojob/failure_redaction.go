package argojob

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

const failureEvidenceLimit = 8 << 10
const failureEvidenceClipped = "\n[evidence truncated]"

// These patterns apply only at capture. Readers never re-interpret retained text.
var (
	evidencePrivateKey = regexp.MustCompile(`(?s)-----BEGIN [A-Z ]*PRIVATE KEY-----.*?(?:-----END [A-Z ]*PRIVATE KEY-----|$)`)
	evidenceAssignment = regexp.MustCompile(`(?i)(["']?[a-z0-9_.-]*(?:password|passwd|pwd|secret|token|api[_-]?key|credential|authorization|access[_-]?key|private[_-]?key|signature)[a-z0-9_.-]*["']?\s*[:=]\s*)(?:\[REDACTED\]|"(?:\\.|[^"\\])*(?:"|$)|'(?:\\.|[^'\\])*(?:'|$)|[^\s,;}\]]+)`)
	evidenceBearer     = regexp.MustCompile(`(?i)\b(?:Bearer|Basic)\s+[a-z0-9_+/=.\-]+`)
	evidenceURL        = regexp.MustCompile(`(https?://)[^\s/@]+@`)
	evidenceToken      = regexp.MustCompile(`\b(?:gh[pousr]_[A-Za-z0-9_]+|github_pat_[A-Za-z0-9_]+|glpat-[A-Za-z0-9_-]+|sk-[A-Za-z0-9_-]+|AKIA[A-Z0-9]{16}|eyJ[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+)\b`)
)

func redactFailureEvidence(text string) string {
	// Bound regexp work as well as storage; an incomplete assignment/key is redacted.
	if len(text) > 64<<10 {
		text = text[:64<<10] + failureEvidenceClipped
	}
	text = strings.ToValidUTF8(text, "")
	text = evidencePrivateKey.ReplaceAllString(text, "[REDACTED PRIVATE KEY]")
	text = evidenceBearer.ReplaceAllString(text, "[REDACTED]")
	text = evidenceAssignment.ReplaceAllString(text, "${1}[REDACTED]")
	text = evidenceURL.ReplaceAllString(text, "${1}[REDACTED]@")
	text = evidenceToken.ReplaceAllString(text, "[REDACTED TOKEN]")
	text = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			return -1
		}
		return r
	}, text)
	if len(text) > failureEvidenceLimit {
		end := failureEvidenceLimit - len(failureEvidenceClipped)
		for !utf8.RuneStart(text[end]) {
			end--
		}
		text = text[:end] + failureEvidenceClipped
	}
	return text
}
