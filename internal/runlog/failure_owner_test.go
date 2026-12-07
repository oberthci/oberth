package runlog

import (
	"errors"
	"syscall"
	"testing"

	"github.com/oberthci/oberth/internal/publicerr"
)

func TestLogStorageDoesNotCallConfigurationOrBugsTransient(t *testing.T) {
	for _, tc := range []struct {
		cause error
		owner publicerr.Owner
	}{
		{syscall.EACCES, publicerr.OwnerOperator},
		{syscall.ENOSPC, publicerr.OwnerOperator},
		{errors.New("unexpected storage failure"), publicerr.OwnerInvariant},
	} {
		e := publicerr.Classify(storage(retainedLogBytesAreUnavailableReason, tc.cause))
		if e.Owner() != tc.owner || e.Retryable() {
			t.Fatal("log store failure became a retryable outage", e)
		}
	}
}
