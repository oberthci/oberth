package stateport

import "testing"

func TestScopedSubscriptionsSurviveReadAndCleanUp(t *testing.T) {
	t.Parallel()
	var hub ChangeHub
	sub := hub.Subscribe(ChangeScope{Repositories: []string{"origin/team/repo"}, Runs: []string{"run"}})
	hub.Publish([]Change{{Repository: "origin/team/repo", Run: "run"}, {Run: "run"}})
	<-sub.C
	select {
	case <-sub.C:
		t.Fatal("keys duplicated the pending wake")
	default:
	}
	// A second commit during a read leaves a fresh hint for the next read.
	hub.Publish([]Change{{Run: "run"}})
	<-sub.C
	sub.Close()
	sub.Close()
	if len(hub.keys) != 0 {
		t.Fatal("empty registry keys survived unsubscribe", len(hub.keys))
	}
}

func TestScopedGenerationTracksPendingCommits(t *testing.T) {
	t.Parallel()
	var hub ChangeHub
	sub := hub.Subscribe(ChangeScope{Runs: []string{"own"}})
	initial := sub.Generation()
	hub.Publish([]Change{{Run: "other"}})
	if sub.Generation() != initial {
		t.Fatal("unrelated fact invalidated a read")
	}
	hub.Publish([]Change{{Run: "own"}})
	first := sub.Generation()
	hub.Publish([]Change{{Run: "own"}})
	if first == initial || sub.Generation() <= first {
		t.Fatal("pending hint lost a later generation")
	}
	<-sub.C
	select {
	case <-sub.C:
		t.Fatal("repeated commits queued wakes")
	default:
	}
	sub.Close()
	last := sub.Generation()
	hub.Publish([]Change{{Authority: true}, {Broadcast: true}, {Run: "own"}})
	if sub.Generation() != last || len(hub.keys) != 0 {
		t.Fatal("closed observer retained a generation owner")
	}
}
