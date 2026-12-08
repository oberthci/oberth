package gitcache

import (
	"errors"
	"testing"

	"github.com/oberthci/oberth/internal/publicerr"
)

func TestNamedReceiveFailuresKeepReleasedOwnership(t *testing.T) {
	for _, err := range []error{
		&receiveRollbackError{errors.New("private native output")},
		&receiveCleanupPendingError{errors.New("private native output")},
		&receiveRepairError{errors.New("private native output")},
	} {
		p := publicerr.Classify(err)
		if p.Code() != publicerr.Unavailable || p.Owner() != publicerr.OwnerInfrastructure || !p.Retryable() {
			t.Fatal("named receive failure was reclassified", p)
		}
	}
}
