package service_test

import (
	"context"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestReceiveAcceptanceDoesNotInspectOrReleaseDefaultHolds(t *testing.T) {
	f := heldFixture(t)
	r, err := f.store.Run(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	r.Origin.AssistDefault = true
	f.store.native.SeedRun(r)
	f.holds.Listing = func(context.Context, stateport.Run) ([]model.LiveHold, error) {
		t.Fatal("push acceptance inspected an unrelated hold")
		return nil, nil
	}
	f.holds.Stop = func(context.Context, stateport.Run, model.LiveHold) error {
		t.Fatal("push acceptance abandoned an unrelated hold")
		return nil
	}
	for _, id := range []string{"newer", "late-older", "late-older"} {
		q := model.CIRequest{ReceiveID: id, Repo: r.Repo, Ref: r.Ref, PreviousSHA: head, ObjectSHA: strings.Repeat("b", 40), CommitSHA: new(strings.Repeat("b", 40)), Actor: caller(), Trigger: model.TriggerBranch}
		b := stateport.BatchAcceptance{ReceiveID: id, Repository: r.Repo, Actor: caller(), Received: []model.CIRequest{q}}
		if _, err := f.s.Accept(t.Context(), b); err != nil {
			t.Fatal(err)
		}
	}
}
