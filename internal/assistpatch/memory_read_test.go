package assistpatch

import (
	"context"
	"errors"
	"fmt"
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

func TestDeliveryPolicyCacheRespectsPatchReservations(t *testing.T) {
	m := NewMemory()
	m.used = MemoryBytes
	policy := func(s *State, _ bool) error {
		if s.PolicyChecked || s.PolicyErr != nil {
			t.Fatal("temporary cache refusal retained policy authority")
		}
		s.PolicyChecked = true
		s.Ignores = map[string][]byte{".gitignore": []byte("cache/\n")}
		return nil
	}
	if err := m.Delivery(t.Context(), "fresh", policy); err != nil {
		t.Fatal("fresh delivery reserved patch work", err)
	}
	if _, exists := m.runs["fresh"]; exists || m.used != MemoryBytes {
		t.Fatal("optional policy exceeded the aggregate patch cap", m.used)
	}
	m.used = 0 // The in-flight work releases its reservation.
	if err := m.Delivery(t.Context(), "fresh", policy); err != nil {
		t.Fatal(err)
	}
	if !m.runs["fresh"].state.PolicyChecked || len(m.runs["fresh"].state.Ignores) != 1 {
		t.Fatal("policy cache did not retry after pressure ended")
	}
	m.Drop("fresh")
	if len(m.runs) != 0 || m.used != 0 || m.cached != 0 {
		t.Fatal("collection retained policy state")
	}
}

func TestFreshDeliveryWithFullRunCache(t *testing.T) {
	m := NewMemory()
	for i := range 256 {
		m.runs[fmt.Sprint(i)] = &slot{gate: make(chan struct{}, 1)}
	}
	if err := m.Delivery(t.Context(), "fresh", func(s *State, _ bool) error {
		if !s.PolicyChecked || s.PolicyErr == nil {
			t.Fatal("full cache did not skip optional policy preparation")
		}
		return nil
	}); err != nil {
		t.Fatal("full patch cache refused fresh sealed source", err)
	}
	if len(m.runs) != 256 || m.used != 0 {
		t.Fatal("fresh delivery retained an overflow cache slot")
	}
}

func TestDeliveryPolicyCacheLeavesOnePatchReservation(t *testing.T) {
	m := NewMemory()
	policy := make([]byte, (MemoryBytes-workBytes)/2-4096-len(".gitignore")-128)
	for _, id := range []string{"first", "second", "overflow"} {
		if err := m.Delivery(t.Context(), id, func(s *State, _ bool) error {
			s.PolicyChecked = true
			s.Ignores = map[string][]byte{".gitignore": policy}
			return nil
		}); err != nil {
			t.Fatal("policy pressure refused sealed source", err)
		}
	}
	if err := m.With(t.Context(), "patch", func(*State, bool) error {
		return context.Canceled // Exercise, then release the whole work reservation.
	}); !errors.Is(err, context.Canceled) {
		t.Fatal("cached fresh policies crowded out patch work", err)
	}
	if _, exists := m.runs["overflow"]; m.used != MemoryBytes-workBytes || exists {
		t.Fatal("policy overflow lost headroom or retained a temporary refusal", m.used)
	}
	m.Drop("first")
	if err := m.Delivery(t.Context(), "overflow", func(s *State, _ bool) error {
		s.PolicyChecked = true
		s.Ignores = map[string][]byte{".gitignore": policy}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if len(m.runs["overflow"].state.Ignores) != 1 {
		t.Fatal("policy did not cache after retained pressure ended")
	}

	for _, id := range []string{"first", "second", "overflow"} {
		m.Drop(id)
	}
	if m.used != 0 || m.cached != 0 || len(m.runs) != 0 {
		t.Fatal("dropping policy cache leaked its charge", m.used)
	}
}
