package service

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/gitport"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestPublicationFailureUsesOwnerNotUnavailableWrapper(t *testing.T) {
	for _, tc := range []struct {
		failure error
		retry   bool
		owner   publicerr.Owner
	}{
		{&gitport.UnavailableError{Op: "forge", DeniedKey: "SHA256:own-key"}, false, publicerr.OwnerOperator},
		{publicerr.New(publicerr.Unavailable, `Store policy "writer" refused`, "Restore the writer policy.", errors.New("secret-SENTINEL")).WithOwner(publicerr.OwnerOperator), false, publicerr.OwnerOperator},
		{publicerr.New(publicerr.Unavailable, "Forge transport is unavailable", "Read state before retrying.", nil), true, publicerr.OwnerInfrastructure},
		{errors.New("secret-SENTINEL"), false, publicerr.OwnerInvariant},
		{&gitport.UnavailableError{Op: "remote"}, true, publicerr.OwnerInfrastructure},
		{&gitport.UnavailableError{Op: "cache", Cause: errors.New("secret-SENTINEL")}, true, publicerr.OwnerInfrastructure},
	} {
		var result stateport.PublicationResult
		var action stateport.Action
		s := &Service{c: Config{Now: func() time.Time { return time.Unix(1, 0) }}}
		// Attempts at the bound exercise final diagnosis without timers or nonces.
		s.failedAttempt(&result, &action, model.Publication{Attempts: 100}, tc.failure)
		if result.Retryable != tc.retry || strings.Contains(result.Detail, "SENTINEL") || !strings.Contains(result.Detail, "Failure owner: "+string(tc.owner)) {
			t.Fatal("publication lost owner or leaked source text", result)
		}
		if !tc.retry && result.Reason == reasonPubRetry {
			t.Fatal("permanent failure got retry advice", result)
		}
	}
}
