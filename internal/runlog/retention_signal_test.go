package runlog

import (
	"testing"
	"time"
)

func TestArchiveCompletionSignalsCollapseWithoutBlocking(t *testing.T) {
	s, _ := archiveStore(t)
	requireArchiveOK(t, s.Append(t.Context(), "run", []byte("output")))
	done := make(chan error, 1)
	go func() {
		for range 3 {
			if err := s.CompleteArchive(t.Context(), "run", "workflow", false); err != nil {
				done <- err
				return
			}
		}
		done <- nil
	}()
	select {
	case err := <-done:
		requireArchiveOK(t, err)
	case <-time.After(time.Second):
		// Drain a blocking-send removal control so its writer can exit.
		for range 3 {
			<-s.RetentionNeeded()
		}
		<-done
		t.Fatal("completed handoff waited for retention")
	}
	if cap(s.RetentionNeeded()) != 1 || len(s.RetentionNeeded()) != 1 {
		t.Fatal("handoffs did not collapse to one signal")
	}
	<-s.RetentionNeeded()
	if err := s.CompleteArchive(t.Context(), "", "workflow", false); err == nil {
		t.Fatal("invalid handoff succeeded")
	}
	select {
	case <-s.RetentionNeeded():
		t.Fatal("failed handoff signaled retention")
	default:
	}
}
