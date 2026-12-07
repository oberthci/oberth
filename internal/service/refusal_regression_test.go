package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/gitport"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestRefusalPermanentOwnerDominatesCancellation(t *testing.T) {
	for _, owner := range []publicerr.Owner{publicerr.OwnerAuthor, publicerr.OwnerOperator, publicerr.OwnerInvariant} {
		for _, cause := range []error{context.Canceled, context.DeadlineExceeded} {
			known := publicerr.New(publicerr.Unavailable, "Policy requires repair", "Correct this policy.", nil).WithOwner(owner)
			failure := errors.Join(known, cause)
			s := &Service{c: Config{Now: func() time.Time { return time.Unix(1, 0) }}}
			var result stateport.PublicationResult
			var action stateport.Action
			s.failedAttempt(&result, &action, model.Publication{Attempts: 1}, failure)
			if result.Retryable {
				t.Errorf("permanent owner=%s cause=%v got retryable=%v reason=%q detail=%q", owner, cause, result.Retryable, result.Reason, result.Detail)
			}
		}
	}
}

func TestRefusalDeniedForgeKeyDoesNotRetryOnTimeout(t *testing.T) {
	failure := &gitport.UnavailableError{Op: "forge", DeniedKey: "SHA256:own-key", Cause: context.DeadlineExceeded}
	e := publicerr.Classify(failure)
	if e.Owner() != publicerr.OwnerOperator || e.Retryable() {
		t.Fatal("invalid fixture", e)
	}
	if transient(failure) {
		t.Fatalf("publication retries refused key despite owner=%s code=%s; cause=%v", e.Owner(), e.Code(), failure.Cause)
	}
}

func TestRefusalPublicationRawCancellationRemainsTemporary(t *testing.T) {
	for _, cause := range []error{context.Canceled, context.DeadlineExceeded} {
		if !transient(cause) {
			t.Fatalf("raw interruption became permanent: %v", cause)
		}
	}
	if transient(nil) || transient(errors.New("private-SENTINEL")) {
		t.Fatal("unknown failure became temporary")
	}
}
