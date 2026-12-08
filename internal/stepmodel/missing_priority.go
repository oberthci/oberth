package stepmodel

import (
	"fmt"
	"regexp"
)

var priorityNameForm = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]*[a-z0-9])?(?:\.[a-z0-9](?:[a-z0-9-]*[a-z0-9])?)*$`)

// MissingPriority rebuilds a public cause from the run's typed reference.
func MissingPriority(d *NativeDiagnostic) (reason, detail string, ok bool) {
	if d == nil || d.Source != "node" || d.Cause != "missing_priority_class" || len(d.ResourceName) > 253 || !priorityNameForm.MatchString(d.ResourceName) {
		return "", "", false
	}
	full := fmt.Sprintf("PriorityClass %q not found", d.ResourceName)
	reason = full
	if len(reason) > 40 {
		reason = "PriorityClass not found"
	}
	return reason, full + ".\nCorrect the workflow reference or ask an operator to restore the missing object before starting a new run.", true
}
