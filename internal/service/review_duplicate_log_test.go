package service_test

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"

	"github.com/oberthci/oberth/internal/gitport"
	"github.com/oberthci/oberth/internal/model"
)

func TestDeliveredSuccessorFailureLogsOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := setup(t)
		movedPromotion(t, f)
		f.source.File = func(context.Context, string, string) (gitport.Ref, gitport.File, error) {
			return gitport.Ref{}, gitport.File{}, &gitport.UnavailableError{Op: "git", Command: "update-ref", Cause: errors.New("permission denied")}
		}
		if !f.timers.Fire() {
			t.Fatal("publication was not armed")
		}
		if len(f.errors) != 1 {
			t.Fatal("delivery duplicated or lost the promotion failure", len(f.errors))
		}
	})
}

func TestReviewRecoveredPromotionFailureLogsOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := setup(t)
		movedPromotion(t, f)
		stopping, stop := context.WithCancel(t.Context())
		push := f.moving.Push
		f.moving.Push = func(ctx context.Context, p model.Publication) (gitport.PublicationReceipt, error) {
			receipt, err := push(ctx, p)
			stop()
			return receipt, err
		}
		rows := f.store.native.PublicationValues()
		if len(rows) != 1 {
			t.Fatalf("want one publication, got %d", len(rows))
		}
		_ = f.s.Deliver(stopping, rows[0].ID)
		for len(f.errors) > 0 {
			<-f.errors
		}
		f.source.File = func(context.Context, string, string) (gitport.Ref, gitport.File, error) {
			return gitport.Ref{}, gitport.File{}, &gitport.UnavailableError{Op: "git", Command: "update-ref", Cause: errors.New("fixture cache is unavailable")}
		}
		if err := f.s.RecoverPublications(t.Context()); err != nil {
			t.Fatal(err)
		}
		count := len(f.errors)
		for len(f.errors) > 0 {
			t.Log(<-f.errors)
		}
		if count != 1 {
			t.Fatalf("one recovered promotion attempt emitted %d failure logs; want 1", count)
		}
	})
}
