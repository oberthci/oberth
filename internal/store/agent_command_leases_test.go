package store

import (
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestCommandLeasesShareOneRowAfterInterruptedCommands(t *testing.T) {
	s := testStore(t)
	now := testOptions().Clock()
	command := commandLeaseFixture(now)
	for i := range 200 {
		if _, err := s.CommandAgentLease(t.Context(), command, fmt.Sprint(i), true); err != nil {
			t.Fatal(err)
		}
	}
	for _, source := range []string{"git", ""} {
		lease := command
		lease.Key, lease.ID, lease.TokenDigest, lease.Source = "key"+source, "id"+source, "digest"+source, source
		ok, err := s.BookAgentLease(t.Context(), lease.Key, lease, "")
		if err != nil || !ok {
			t.Fatalf("book %q with interrupted commands: %v, %v", source, ok, err)
		}
	}
	if _, err := s.CommandAgentLease(t.Context(), command, "person", true); err != nil {
		t.Fatal(err)
	}
	assertCommandLeaseRows(t, s, now.Add(stateport.AgentLeaseTTL-time.Second), 3)
	assertCommandLeaseRows(t, s, now.Add(stateport.AgentLeaseTTL), 0)
	page, err := s.Events(t.Context(), stateport.EventFilter{Limit: 1})
	if err != nil || page.LatestID != 0 {
		t.Fatalf("lease bookkeeping emitted events: latest=%d (%v)", page.LatestID, err)
	}
}

func TestEndingOneCommandKeepsParallelCommandVisible(t *testing.T) {
	s := testStore(t)
	now := testOptions().Clock()
	command := commandLeaseFixture(now)
	var workers sync.WaitGroup
	for _, member := range []string{"first", "second"} {
		workers.Go(func() {
			if _, err := s.CommandAgentLease(t.Context(), command, member, true); err != nil {
				t.Error(err)
			}
		})
	}
	workers.Wait()
	if err := s.EndCommandAgentLease(t.Context(), command.Key, "first", now); err != nil {
		t.Fatal(err)
	}
	assertCommandLeaseRows(t, s, now, 1)
	if _, err := s.CommandAgentLease(t.Context(), command, "first", false); err == nil {
		t.Fatal("ended member retained access")
	}
	if _, err := s.CommandAgentLease(t.Context(), command, "second", false); err != nil {
		t.Fatal(err)
	}
	if err := s.EndCommandAgentLease(t.Context(), command.Key, "second", now); err != nil {
		t.Fatal(err)
	}
	assertCommandLeaseRows(t, s, now, 0)
}

func commandLeaseFixture(now time.Time) stateport.AgentLease {
	return stateport.AgentLease{ID: "shared", Key: "command-group", Source: "cli", Vendor: "cli", Started: now,
		Label: model.IssueSession{Owner: "fixture", Agent: "person"}, Action: model.AgentAction{Operation: "run_get", At: now}}
}

func assertCommandLeaseRows(t *testing.T, s *Store, now time.Time, want int) {
	t.Helper()
	rows, err := s.LiveAgentLeases(t.Context(), now)
	if err != nil || len(rows) != want {
		t.Fatalf("live lease count = %d, want %d (%v)", len(rows), want, err)
	}
}
