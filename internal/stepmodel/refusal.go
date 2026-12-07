package stepmodel

import "github.com/oberthci/oberth/internal/publicerr"

// FailureClassForOwner retains the producing boundary's owner in run evidence.
func FailureClassForOwner(owner publicerr.Owner) FailureClass {
	switch owner {
	case publicerr.OwnerAuthor:
		return FailureAuthor
	case publicerr.OwnerOperator:
		return FailureOperator
	case publicerr.OwnerInfrastructure:
		return FailureInfrastructure
	case publicerr.OwnerInvariant:
		return FailureInvariant
	}
	return FailureUnknown
}

// NativeRefusal rebuilds public policy facts without native messages or values.
func NativeRefusal(d *NativeDiagnostic) (reason, detail string, ok bool) {
	if d == nil || (d.Source != "node" && (d.Source != "pod" || d.Cause != "startup_refused")) {
		return "", "", false
	}
	switch d.Cause {
	case "startup_refused":
		return "failed before starting", "Ask the operator to inspect Pod startup configuration before starting a new run.", true
	case "pod_security":
		reason, ok = publicerr.PodSecurityReason(d.ResourceName)
		if !ok {
			return "", "", false
		}
		return reason, reason + ".\nCorrect the workload security settings to satisfy this namespace policy.", true
	case "pod_access":
		return "Pod create permission denied", "Ask the operator to repair permission to create Pods in the pipeline namespace before starting a new run.", true
	case "admission_denied":
		return "Pod refused by the cluster", "Ask the operator to inspect the namespace admission rules before starting a new run.", true
	case "quota":
		return quotaRefusalDetail(d)
	}
	return "", "", false
}

func quotaRefusalDetail(d *NativeDiagnostic) (string, string, bool) {
	if !publicerr.NativeName(d.ResourceName) || !d.Owner.Valid() {
		return "", "", false
	}
	reason, detail := publicerr.ObjectReason("ResourceQuota", d.ResourceName, "exceeded")
	remedy := publicerr.QuotaRemedy(d.Owner)
	return reason, detail + ".\n" + remedy, true
}
