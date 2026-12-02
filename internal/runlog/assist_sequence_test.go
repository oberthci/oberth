package runlog

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"
)

func TestAssistSequenceDoesNotWaitForGate(t *testing.T) {
	s := newStore(t, 4096)
	entry := native("held")
	if err := s.Assist(t.Context(), "run", entry, AssistCapture{Source: io.NopCloser(strings.NewReader("original error\n")), Sequence: 2, Banner: "resuming step\n"}); err != nil {
		t.Fatal(err)
	}
	if err := s.lock(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer s.unlock()
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	for _, tc := range []struct {
		id, node, container string
		want                int64
	}{{"run", entry.NodeID, entry.Container, 2}, {"other", entry.NodeID, entry.Container, 0}, {"run", "other", entry.Container, 0}, {"run", entry.NodeID, "other", 0}} {
		sequence, err := s.AssistSequence(ctx, tc.id, Selector{NodeID: tc.node, Container: tc.container})
		if err != nil || sequence != tc.want {
			t.Fatal("sequence lookup waited for the gate or crossed a container", tc, sequence, err)
		}
	}
	cancel()
	if _, err := s.AssistSequence(ctx, "run", Selector{NodeID: entry.NodeID, Container: entry.Container}); !errors.Is(err, context.Canceled) {
		t.Fatal("canceled sequence read succeeded", err)
	}
}

func TestAssistSequenceRestoredByObservation(t *testing.T) {
	s := newStore(t, 4096)
	entry := native("held")
	entry.State = Following
	if err := s.Assist(t.Context(), "run", entry, AssistCapture{Source: io.NopCloser(strings.NewReader("original error\n")), Sequence: 3, Banner: "resuming step\n"}); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(t.Context(), s.directory, 4096)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	selector := Selector{NodeID: entry.NodeID, Container: entry.Container}
	for range 2 {
		if err := reopened.Track(t.Context(), "run", []ContainerLog{entry}); err != nil {
			t.Fatal(err)
		}
		checkObservedAssistSequence(t, reopened, selector, 3)
	}
	r, err := reopened.Reserve(t.Context(), "run", entry)
	if err != nil || r == nil {
		t.Fatal(r, err)
	}
	checkObservedAssistSequence(t, reopened, selector, 3)
	if err := r.Release(t.Context()); err != nil {
		t.Fatal(err)
	}
	reopened.KeepFollowing("run", nil)
	checkObservedAssistSequence(t, reopened, selector, 0)
}

func checkObservedAssistSequence(t *testing.T, s *Store, selector Selector, want int64) {
	t.Helper()
	sequence, err := s.AssistSequence(t.Context(), "run", selector)
	if err != nil || sequence != want {
		t.Fatal("observation changed the durable sequence", sequence, want, err)
	}
}

func TestAssistSequenceKeepsPhysicalFollowBinding(t *testing.T) {
	s := newStore(t, 4096)
	first := native("held")
	if err := s.Assist(t.Context(), "run", first, AssistCapture{Source: io.NopCloser(strings.NewReader("original error\n")), Sequence: 1, Banner: "resuming step\n"}); err != nil {
		t.Fatal(err)
	}
	second := first
	second.State, second.PodUID, second.PodName = Following, "replacement-uid", "replacement-pod"
	if err := s.Track(t.Context(), "run", []ContainerLog{second}); err != nil {
		t.Fatal(err)
	}
	s.KeepFollowing("run", []ContainerLog{second})
	entries, err := s.Containers(t.Context(), "run")
	if err != nil || len(entries) != 2 || entries[0].State != Interrupted || entries[1].State != Following {
		t.Fatal("follow lookup crossed physical containers", entries, err)
	}
	checkObservedAssistSequence(t, s, Selector{NodeID: second.NodeID, Container: second.Container}, 0)
}
