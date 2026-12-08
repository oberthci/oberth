package service

import (
	"errors"
	"fmt"
	"testing"

	"github.com/oberthci/oberth/internal/gitport"
)

func TestNamedGitOutagesKeepReleasedPublicationRecovery(t *testing.T) {
	for _, failure := range []error{
		&gitport.UnavailableError{Op: "remote"},
		&gitport.UnavailableError{Op: "cache", Cause: errors.New("private native diagnostic")},
		fmt.Errorf("publication read: %w", &gitport.UnavailableError{Op: "push"}),
	} {
		if !transient(failure) {
			t.Fatalf("named Git outage lost released recovery: %T", failure)
		}
	}
}
