package gitssh

import (
	"testing"

	"github.com/oberthci/oberth/internal/publicerr"
)

func TestNamedSSHFailuresKeepReleasedOwnership(t *testing.T) {
	for _, stage := range []int{ended, refused} {
		p := publicerr.Classify(interrupted(t.Context(), "git-upload-pack repo", stage))
		if p.Code() != publicerr.Unavailable || p.Owner() != publicerr.OwnerInfrastructure || !p.Retryable() {
			t.Fatal("named SSH interruption was reclassified", p)
		}
	}
	if p := publicerr.Classify(failure(reasonConfig)); p.Code() != publicerr.InvalidInput || p.Owner() != publicerr.OwnerAuthor || p.Retryable() {
		t.Fatal("named SSH configuration was reclassified", p)
	}
}
