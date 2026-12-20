package service_test

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/model"
	ports "github.com/oberthci/oberth/internal/service/contracttest"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestPickupRepeatReadBypassesBusyGate(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f, h := pickupReadFixture(t)
		started, release := make(chan struct{}), make(chan struct{})
		holds := f.c.Holds.(ports.HoldExecFuncs)
		holds.PickupFunc = func(context.Context, stateport.Run, model.LiveHold, *int64) (time.Time, error) {
			close(started)
			<-release
			return f.c.Now().Add(time.Duration(h.RemainingMS) * time.Millisecond), nil
		}
		f.c.Holds = holds
		f.restart(t)
		claimed := make(chan error, 1)
		go func() {
			_, err := claimHold(t, f, workerCaller(), nil)
			claimed <- err
		}()
		<-started
		read := make(chan error, 1)
		go func() { read <- readPickup(t, f, "log") }()
		synctest.Wait()
		select {
		case err := <-read:
			if err != nil {
				t.Error(err)
			}
		default:
			t.Error("log read waited for the hold action gate")
		}
		close(release)
		if err := <-claimed; err != nil {
			t.Fatal(err)
		}
	})
}
