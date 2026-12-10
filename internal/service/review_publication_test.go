package service_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/gitport"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestReviewPublicationKeepsPrivateCauseFromScopedReader(t *testing.T) {
	f := setup(t)
	reader := caller()
	if reader.Admin {
		t.Fatal("fixture must be a scoped non-administrator")
	}
	p := finishPublication(t, f, f.seed(stepmodel.RunRunning))
	cause := &gitport.UnavailableError{Op: "git", Cause: errors.New("private-native-diagnostic-SENTINEL")}
	f.moving.Push = func(context.Context, model.Publication) (gitport.PublicationReceipt, error) {
		return gitport.PublicationReceipt{}, cause
	}
	if err := f.s.Deliver(t.Context(), p.ID); err != nil {
		t.Fatal(err)
	}
	call, err := f.s.PreparePublicationList(t.Context(), apicontract.Caller{Actor: reader}, apicontract.PublicationListArgs{Repo: repository})
	if err != nil {
		t.Fatal(err)
	}
	page, err := call(t.Context())
	if err != nil || len(page.Publications) != 1 {
		t.Fatalf("read: %v count=%d", err, len(page.Publications))
	}
	if strings.Contains(page.Publications[0].Detail, "SENTINEL") {
		t.Fatal("scoped publication response contains the private native cause")
	}
	if !strings.Contains(page.Publications[0].Detail, cause.Reason()) || !strings.Contains(page.Publications[0].Detail, cause.Remedy()) {
		t.Fatal("public Git diagnosis lost", page.Publications[0].Detail)
	}
	select {
	case logged := <-f.errors:
		if !errors.Is(logged, cause) || !strings.Contains(logged.Error(), "SENTINEL") {
			t.Fatal("operator lost private diagnosis", logged)
		}
	default:
		t.Fatal("private publication failure was not logged for the operator")
	}
}

func TestPublicationDiagnosticsReachScopedAndAdminPromotionReaders(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := setup(t)
		f.seed(stepmodel.RunPassed)
		out := promote(t, f)
		cause := &gitport.UnavailableError{Op: "git", Cause: errors.New("private-native-diagnostic-SENTINEL")}
		f.moving.Push = func(context.Context, model.Publication) (gitport.PublicationReceipt, error) {
			return gitport.PublicationReceipt{}, cause
		}
		if !f.timers.Fire() {
			t.Fatal("publication not armed")
		}
		for _, reader := range []actor.Actor{caller(), admin()} {
			call, err := f.s.PreparePromoteStatus(t.Context(), apicontract.Caller{Actor: reader}, apicontract.PromoteStatusArgs{ID: out.ID, TimeoutS: 1})
			if err != nil {
				t.Fatal(err)
			}
			page, err := call(t.Context())
			if err != nil || page.Publication == nil {
				t.Fatalf("promotion read: %v %+v", err, page)
			}
			detail := page.Publication.Detail
			if strings.Contains(detail, "SENTINEL") || !strings.Contains(detail, cause.Reason()) || !strings.Contains(detail, cause.Remedy()) {
				t.Fatal("publication lost safe operator diagnosis", reader.Admin, detail)
			}
		}
	})
}
