package stepmodel

import (
	"github.com/oberthci/oberth/internal/publicerr"
)

// MissingObjectRemedy explains the repair needed before another run.
const MissingObjectRemedy = "Correct the workflow reference or ask an operator to restore the missing object before starting a new run."

// MissingObject rebuilds a bounded reason and detail from a missing reference.
// Only the referenced name is retained; admission messages can contain secrets.
func MissingObject(d *NativeDiagnostic) (reason, detail string, ok bool) {
	if d == nil || (d.Source != "node" && d.Source != "pod") || !publicerr.NativeName(d.ResourceName) {
		return "", "", false
	}
	kind := ""
	switch d.Cause {
	case "missing_priority_class":
		kind = "PriorityClass"
	case "missing_service_account":
		kind = "ServiceAccount"
	case "missing_config_map":
		kind = "ConfigMap"
	case "missing_secret":
		kind = "Secret"
	case "missing_pvc":
		kind = "PVC"
	default:
		return "", "", false
	}
	reason, full := publicerr.ObjectReason(kind, d.ResourceName, "not found")
	return reason, full + ".\n" + MissingObjectRemedy, true
}
