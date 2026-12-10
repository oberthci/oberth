package publicerr

import (
	"errors"
	"strings"
	"testing"
)

func TestUnknownFailureRequiresOperatorDiagnosis(t *testing.T) {
	cause := errors.New("private-SENTINEL")
	p := Classify(cause)
	if p.Code() != Invariant || p.Remedy() != "Report this failure with the available diagnostics to the Oberth operator." || strings.Contains(p.Error(), "SENTINEL") || !errors.Is(p, cause) {
		t.Fatal("unknown failure invented a caller fix or exposed private data", p)
	}
}
