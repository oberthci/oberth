package service

import (
	"context"
	"testing"
	"testing/synctest"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

type recordedPickupStore struct{ HoldStore }

func (recordedPickupStore) AssistCycle(context.Context, stateport.HoldAction) (model.AssistCycle, error) {
	return model.AssistCycle{Sequence: 1, Actor: "reader", Outcome: "open"}, nil
}

func TestPickupRepeatReadBypassesBusyGate(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := &Service{gates: map[string]*gate{}, c: Config{HoldStore: recordedPickupStore{}}}
		release, err := s.acquire(t.Context(), "hold:run")
		if err != nil {
			t.Fatal(err)
		}
		defer release()
		h := model.LiveHold{HeldNotice: model.HeldNotice{RunID: "run", NodeID: "node", PodUID: "pod", Generation: 1}, State: "held", PodName: "pod"}
		r := stateport.Run{}
		r.ID = "run"
		done := make(chan error, 1)
		go func() {
			done <- s.recordHoldPickups(t.Context(), actor.Actor{Identity: "reader"}, r, []model.LiveHold{h})
		}()
		synctest.Wait()
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
		default:
			t.Error("repeat pickup waited for the hold write gate")
		}
	})
}
