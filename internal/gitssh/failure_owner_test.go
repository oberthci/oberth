package gitssh

import (
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/publicerr"
)

func TestSSHCommandRefusalRequiresRepairBeforeRetry(t *testing.T) {
	for _, stage := range []int{ended, refused} {
		p := publicerr.Classify(interrupted(t.Context(), "git-upload-pack repo", stage))
		if p.Owner() != publicerr.OwnerOperator || p.Retryable() || strings.Contains(p.Remedy(), "again in a moment") {
			t.Fatal("SSH refusal suggested unchanged retry", p)
		}
	}
	if p := publicerr.Classify(failure(reasonConfig)); p.Owner() != publicerr.OwnerOperator || p.Retryable() {
		t.Fatal("local SSH configuration was attributed to pipeline author", p)
	}
}
