package service

import (
	"context"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"testing"
	"time"
)

func TestReleasedPublicationInterruptionDetail(t *testing.T) {
	for _, cause := range []error{context.Canceled, context.DeadlineExceeded} {
		s := &Service{c: Config{Now: func() time.Time { return time.Unix(1, 0) }}}
		var result stateport.PublicationResult
		var action stateport.Action
		s.failedAttempt(&result, &action, model.Publication{Attempts: 1}, cause)
		if !result.Retryable || result.Reason != reasonPubRetry || result.Detail != cause.Error() || len(action.Events) != 0 {
			t.Fatalf("released interruption changed: %+v", result)
		}
	}
}
