package argojob

import (
	"regexp"
	"strings"

	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stepmodel"
)

var (
	missingPriorityForm  = regexp.MustCompile(`^no PriorityClass with name ([a-z0-9.-]+) was found$`)
	missingObjectForm    = regexp.MustCompile(`^((?i:priorityclass(?:es)?(?:\.scheduling\.k8s\.io)?|serviceaccounts?|configmaps?|secrets?|persistentvolumeclaims?)) "([a-z0-9.-]+)" not found$`)
	missingAccountLookup = regexp.MustCompile(`^error looking up service account [a-z0-9.-]+/[a-z0-9.-]+: `)
)

// Match complete admission causes, never policy text containing a missing-object
// phrase. No surrounding values from a webhook or API error become public facts.
func missingPodObject(message string) (diagnosis, bool) {
	_, body, ok := strings.Cut(message, " is forbidden: ")
	if !ok {
		return diagnosis{}, false
	}
	fact := &stepmodel.NativeDiagnostic{Source: "node", Owner: publicerr.OwnerOperator}
	if match := missingPriorityForm.FindStringSubmatch(body); match != nil {
		fact.Cause, fact.ResourceName = "missing_priority_class", match[1]
	} else {
		body = missingAccountLookup.ReplaceAllString(body, "")
		match := missingObjectForm.FindStringSubmatch(body)
		if match == nil {
			return diagnosis{}, false
		}
		fact.ResourceName = match[2]
		kind := strings.ToLower(match[1])
		switch {
		case strings.HasPrefix(kind, "priorityclass"):
			fact.Cause = "missing_priority_class"
		case strings.HasPrefix(kind, "serviceaccount"):
			fact.Cause = "missing_service_account"
		case strings.HasPrefix(kind, "configmap"):
			fact.Cause = "missing_config_map"
		case strings.HasPrefix(kind, "secret"):
			fact.Cause = "missing_secret"
		case strings.HasPrefix(kind, "persistentvolumeclaim"):
			fact.Cause = "missing_pvc"
		}
	}
	reason, detail, ok := stepmodel.MissingObject(fact)
	return diagnosis{reason: reason, detail: detail, container: "main", class: stepmodel.FailureOperator, fact: fact}, ok
}
