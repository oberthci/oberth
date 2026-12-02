package store

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/stateport"
)

func TestChangeWakeSeesAdvancedEventGeneration(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := &Store{}
		s.options.Clock = func() time.Time {
			// Publication can wake a consumer before the writer's next statement.
			if got := s.eventGeneration.Load(); got != 8 {
				t.Error("fanout began before raw read generation advanced", got)
			}
			// Let the consumer observe any wake at each fanout measurement boundary.
			synctest.Wait()
			return time.Time{}
		}
		s.eventGeneration.Store(7)
		sub := s.Subscribe(stateport.ChangeScope{All: true})
		defer sub.Close()
		seen := make(chan uint64, 1)
		go func() {
			<-sub.C
			seen <- s.eventGeneration.Load()
		}()
		s.noteChange(stateport.Change{Repository: "origin/team/repo"})
		s.publishChanges()
		if got := <-seen; got != 8 {
			t.Fatal("subscriber woke before raw read generation advanced", got)
		}
	})
}
