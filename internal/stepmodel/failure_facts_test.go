package stepmodel_test

import (
	"github.com/oberthci/oberth/internal/stepmodel"
	"testing"
)

func TestFailureFactsCloneDetached(t *testing.T) {
	d := &stepmodel.NativeDiagnostic{FailureFacts: []stepmodel.FailureFact{{Kind: "Pod", Reason: "OOMKilled", ExitCode: new(int32(137))}}}
	copy := d.Clone()
	copy.FailureFacts[0].Reason = "Error"
	*copy.FailureFacts[0].ExitCode = 1
	if d.FailureFacts[0].Reason != "OOMKilled" || *d.FailureFacts[0].ExitCode != 137 {
		t.Fatal("clone mutated stored failure facts", d)
	}
}
