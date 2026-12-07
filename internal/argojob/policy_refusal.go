package argojob

import (
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stepmodel"
	"strings"
)

func podRefusalDiagnosis(message string) diagnosis {
	if missing, ok := missingPodObject(message); ok {
		return missing
	}
	fact := &stepmodel.NativeDiagnostic{Source: "node", Cause: "admission_denied", Owner: publicerr.OwnerOperator}
	if profile := publicerr.PodSecurityProfile(message); profile != "" {
		fact.Cause, fact.ResourceName, fact.Owner = "pod_security", profile, publicerr.OwnerAuthor
	} else if strings.Contains(message, `cannot create resource "pods"`) {
		fact.Cause = "pod_access"
	}
	reason, detail, _ := stepmodel.NativeRefusal(fact)
	return diagnosis{reason: reason, detail: detail, container: "main", class: stepmodel.FailureClassForOwner(fact.Owner), fact: fact}
}

func quotaDiagnosis(message string) diagnosis {
	name, owner, _ := publicerr.Quota(message)
	fact := &stepmodel.NativeDiagnostic{Source: "node", Cause: "quota", ResourceName: name, Owner: owner}
	_, detail, ok := stepmodel.NativeRefusal(fact)
	if !ok {
		detail = "Ask the operator to inspect the namespace quota before starting a new run."
	}
	return diagnosis{detail: detail, container: "main", class: stepmodel.FailureClassForOwner(owner), fact: fact}
}
