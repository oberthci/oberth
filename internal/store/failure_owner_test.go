package store

import (
	"context"
	"errors"
	"strings"
	"syscall"
	"testing"

	"github.com/oberthci/oberth/internal/publicerr"
)

func TestDatabaseFailuresKeepOwnerAndDoNotDiscloseNativeNames(t *testing.T) {
	for _, tc := range []struct {
		cause error
		owner publicerr.Owner
	}{
		{context.DeadlineExceeded, publicerr.OwnerInfrastructure},
		{syscall.EACCES, publicerr.OwnerOperator},
		{syscall.EROFS, publicerr.OwnerOperator},
		{syscall.ENOSPC, publicerr.OwnerOperator},
		{errors.New("SQL table private-SENTINEL missing"), publicerr.OwnerInvariant},
		{publicerr.New(publicerr.InvalidInput, `Issue title is invalid`, "Correct this issue title.", nil), publicerr.OwnerAuthor},
	} {
		e := publicerr.Classify(databaseError(tc.cause))
		if e.Owner() != tc.owner || e.Retryable() != (tc.owner == publicerr.OwnerInfrastructure) || strings.Contains(e.Error(), "SENTINEL") {
			t.Fatal("database failure became outage or leaked a private name", e)
		}
	}
}
