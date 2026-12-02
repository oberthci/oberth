package store

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestCommittedSnapshotWorkingSetIsBounded(t *testing.T) {
	for _, large := range []bool{false, true} {
		t.Run(map[bool]string{false: "variants", true: "bytes"}[large], func(t *testing.T) {
			checkCommittedSnapshotWorkingSet(t, large)
		})
	}
}

func checkCommittedSnapshotWorkingSet(t *testing.T, large bool) {
	t.Helper()
	s := &Store{}
	calls := 0
	read := func(_ context.Context, f stateport.EventFilter) (model.EventPage, error) {
		calls++
		page := model.EventPage{NextAfterID: f.After}
		if large {
			page.Events = make([]model.AgentEvent, 400)
			for i := range page.Events {
				page.Events[i].Data = make([]byte, model.MaxEventDataBytes)
			}
		}
		return page, nil
	}
	count := 20
	if large {
		count = 2
	}
	for i := range count {
		_, err := s.sharedEventPage(t.Context(), stateport.EventFilter{After: int64(i)}, read)
		requireOK(t, err)
	}
	_, err := s.sharedEventPage(t.Context(), stateport.EventFilter{}, read)
	requireOK(t, err)
	if calls != count {
		t.Fatal("first bounded snapshot was not retained", calls)
	}
	_, err = s.sharedEventPage(t.Context(), stateport.EventFilter{After: int64(count - 1)}, read)
	requireOK(t, err)
	if calls != count+1 {
		t.Fatal("raw snapshot working set grew without a bound", calls)
	}
	s.eventGeneration.Add(1)
	_, err = s.sharedEventPage(t.Context(), stateport.EventFilter{}, read)
	requireOK(t, err)
	if calls != count+2 {
		t.Fatal("new generation retained an older snapshot", calls)
	}
}

func TestCommittedSnapshotDoesNotRetainErrorsOrIgnoreCancellation(t *testing.T) {
	s := &Store{}
	calls := 0
	failure := errors.New("read failed")
	read := func(context.Context, stateport.EventFilter) (model.EventPage, error) {
		calls++
		if calls == 1 {
			return model.EventPage{}, failure
		}
		return model.EventPage{NextAfterID: 7}, nil
	}
	if _, err := s.sharedEventPage(t.Context(), stateport.EventFilter{}, read); !errors.Is(err, failure) {
		t.Fatal("raw read failure disappeared", err)
	}
	page, err := s.sharedEventPage(t.Context(), stateport.EventFilter{}, read)
	requireOK(t, err)
	if calls != 2 || page.NextAfterID != 7 {
		t.Fatal("failed snapshot was retained", calls, page)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := s.sharedEventPage(ctx, stateport.EventFilter{}, read); !errors.Is(err, context.Canceled) {
		t.Fatal("cached snapshot ignored caller cancellation", err)
	}
	if calls != 2 {
		t.Fatal("cancelled reader reopened a raw query", calls)
	}
}

func TestOlderFlightCannotOccupyNewGeneration(t *testing.T) {
	s := &Store{}
	release := make(chan struct{})
	old := make(chan error, 1)
	started := make(chan struct{})
	var calls atomic.Int64
	read := func(_ context.Context, f stateport.EventFilter) (model.EventPage, error) {
		if f.After == 1 {
			close(started)
			<-release
		}
		if f.After == 2 {
			calls.Add(1)
		}
		page := model.EventPage{}
		if f.After != 3 {
			page.Events = make([]model.AgentEvent, 400)
			for i := range page.Events {
				page.Events[i].Data = make([]byte, model.MaxEventDataBytes)
			}
		}
		return page, nil
	}
	go func() { _, err := s.sharedEventPage(t.Context(), stateport.EventFilter{After: 1}, read); old <- err }()
	<-started
	s.eventGeneration.Add(1)
	_, err := s.sharedEventPage(t.Context(), stateport.EventFilter{After: 3}, read)
	requireOK(t, err)
	close(release)
	requireOK(t, <-old)
	for range 2 {
		_, err := s.sharedEventPage(t.Context(), stateport.EventFilter{After: 2}, read)
		requireOK(t, err)
	}
	if calls.Load() != 1 {
		t.Fatal("older flight displaced the new generation working set", calls.Load())
	}
}
