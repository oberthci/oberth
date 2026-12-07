package stepmodel

import (
	"fmt"
	"regexp"
)

// MissingObjectRemedy explains the repair needed before another run.
const MissingObjectRemedy = "Correct the workflow reference or ask an operator to restore the missing object before starting a new run."

var missingObjectName = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]*[a-z0-9])?(?:\.[a-z0-9](?:[a-z0-9-]*[a-z0-9])?)*$`)

// MissingObject rebuilds a bounded reason and detail from a missing reference.
// Only the referenced name is retained; admission messages can contain secrets.
func MissingObject(d *NativeDiagnostic) (reason, detail string, ok bool) {
	if d == nil || d.Source != "node" || len(d.ResourceName) > 253 || !missingObjectName.MatchString(d.ResourceName) {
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
	full := fmt.Sprintf("%s %q not found", kind, d.ResourceName)
	reason = full
	if len(reason) > 40 {
		reason = kind + " not found"
	}
	return reason, full + ".\n" + MissingObjectRemedy, true
}
