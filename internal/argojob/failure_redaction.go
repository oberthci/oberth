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
	evidenceAssignment = regexp.MustCompile(`(?i)["']?[a-z0-9_.-]*(?:password|passwd|pwd|secret|token|api[_-]?key|credential|authorization|access[_-]?key|private[_-]?key|signature)[a-z0-9_.-]*["']?\s*[:=]\s*`)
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
	// Preserve whitespace boundaries before matching; remove other controls so
	// they cannot split a secret key.
	text = strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) || unicode.Is(unicode.Z, r) {
			return ' '
		}
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, text)
	text = evidencePrivateKey.ReplaceAllString(text, "[REDACTED PRIVATE KEY]")
	text = evidenceBearer.ReplaceAllString(text, "[REDACTED]")
	// Native prose has no trusted value grammar. Withhold the remainder of an
	// assignment-bearing message, including block scalars and nested collections.
	if match := evidenceAssignment.FindStringIndex(text); match != nil {
		text = text[:match[1]] + "[REDACTED]"
	}
	text = evidenceURL.ReplaceAllString(text, "${1}[REDACTED]@")
	text = evidenceToken.ReplaceAllString(text, "[REDACTED TOKEN]")
	return limitFailureEvidence(text)
}

func limitFailureEvidence(text string) string {
	if len(text) > failureEvidenceLimit {
		end := failureEvidenceLimit - len(failureEvidenceClipped)
		for !utf8.RuneStart(text[end]) {
			end--
		}
		text = text[:end] + failureEvidenceClipped
	}
	return text
}

// Object ownership authorizes the event, not the objects mentioned in its prose.
// No capture caller can authorize those references for every future run reader.
// Drop quoted values and qualified references; withhold ambiguous resource-name
// prose rather than trying to infer whether a word is an accessible object name.
var (
	evidenceQuoted    = regexp.MustCompile(`"(?:\\.|[^"\\])*(?:"|$)|'(?:\\.|[^'\\])*(?:'|$)`)
	evidenceQualified = regexp.MustCompile(`\b[a-zA-Z0-9_.-]+/[a-zA-Z0-9_./-]+`)
	evidenceObject    = regexp.MustCompile(`(?i)\b(?:pods?|workflows?|secrets?|configmaps?|nodes?|namespaces?|polic(?:y|ies)|webhooks?|resourcequotas?|quota|serviceaccounts?|persistentvolumes?|persistentvolumeclaims?|services?|deployments?|replicasets?|jobs?|volumes?|claims?|resources?)(?:\.[a-z0-9_.-]+)?\s*(?:[:/]\s*|\s+)([^\s;,]+)`)
)

func redactFailureMessage(text string) string {
	text = redactFailureEvidence(text)
	if evidenceObject.MatchString(text) {
		return "[native object references withheld]"
	}
	text = evidenceQuoted.ReplaceAllString(text, "[REDACTED OBJECT]")
	return evidenceQualified.ReplaceAllString(text, "[REDACTED OBJECT]")
}

func redactFailureSource(source string) string {
	return strings.ReplaceAll(redactFailureMessage(source), "\n", " ")
}
