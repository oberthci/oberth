package stateport_test

import (
	"testing"

	"github.com/oberthci/oberth/internal/stateport"
)

func TestObservationChangesWakeOnlyTheirTask(t *testing.T) {
	var hub stateport.ChangeHub
	target := hub.Subscribe(stateport.ChangeScope{Observations: []string{"target"}})
	other := hub.Subscribe(stateport.ChangeScope{Observations: []string{"other"}})
	domain := hub.Subscribe(stateport.ChangeScope{All: true})
	defer target.Close()
	defer other.Close()
	defer domain.Close()
	hub.Publish([]stateport.Change{{Observation: "target"}})
	select {
	case <-target.C:
	default:
		t.Fatal("task was not woken")
	}
	for _, sub := range []stateport.Subscription{other, domain} {
		select {
		case <-sub.C:
			t.Fatal("unrelated observer woke for task metadata")
		default:
		}
	}
}
