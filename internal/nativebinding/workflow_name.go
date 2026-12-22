package nativebinding

import (
	"crypto/sha256"
	"encoding/hex"
)

// CreateOutcomeUnknown identifies a create with no confirmed native result.
// Read or persistence failures carry their own errors instead of this subtype.
const CreateOutcomeUnknown = "workflow_create_unknown"

// WorkflowName is the fixed-length run- plus 32 lowercase hexadecimal digits
// used by wiring for both creation and unbound recovery. Distinct names cannot
// extend one another with a dash; task-result admission relies on that property.
func WorkflowName(runID string) string {
	sum := sha256.Sum256([]byte(runID))
	return "run-" + hex.EncodeToString(sum[:16])
}
