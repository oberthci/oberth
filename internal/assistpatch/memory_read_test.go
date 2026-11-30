package assistpatch

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
)

func TestRefusedAssistMemoryLeavesNoCapacity(t *testing.T) {
	m := NewMemory()
	for i := 0; i < 300; i++ {
		if err := m.With(t.Context(), string(rune(i)), func(*State, bool) error { return Unavailable() }); err == nil {
			t.Fatal("absent read succeeded")
		}
		if len(m.runs) != 0 || m.used != 0 {
			t.Fatal("refused read retained capacity", len(m.runs), m.used)
		}
	}
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	_ = m.With(canceled, "canceled", func(*State, bool) error { return Unavailable() })
	if len(m.runs) != 0 || m.used != 0 {
		t.Fatal("canceled read retained capacity")
	}
}

func TestRefusedAssistMemoryKeepsReleaseAndCollectionSerialized(t *testing.T) {
	for _, collect := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) { checkRefusedMemorySerialization(t, collect) })
	}
}

func checkRefusedMemorySerialization(t *testing.T, collect bool) {
	t.Helper()
	m := NewMemory()
	entered, unblock := make(chan struct{}), make(chan struct{})
	first, next := make(chan error, 1), make(chan error, 1)
	go func() {
		first <- m.With(t.Context(), "run", func(*State, bool) error {
			close(entered)
			<-unblock
			return Unavailable()
		})
	}()
	<-entered
	go func() {
		next <- m.With(t.Context(), "run", func(s *State, present bool) error {
			if present {
				return errors.New("failed read published state")
			}
			s.Patch = []byte("sealed release")
			return nil
		})
	}()
	synctest.Wait()
	if collect {
		go m.Drop("run")
		synctest.Wait()
	}
	close(unblock)
	if <-first == nil {
		t.Fatal("refused read succeeded")
	}
	err := <-next
	synctest.Wait()
	if collect {
		if len(m.runs) != 0 || m.used != 0 {
			t.Fatal("collection retained state")
		}
	} else if err != nil || len(m.runs) != 1 || string(m.runs["run"].state.Patch) != "sealed release" {
		t.Fatal("failed read disconnected queued release", err)
	}
}
