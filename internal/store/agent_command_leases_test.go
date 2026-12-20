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
		if _, err := s.CommandAgentLease(t.Context(), command, fmt.Sprint(i), idleCommand); err != nil {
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
	if _, err := s.CommandAgentLease(t.Context(), command, "person", idleCommand); err != nil {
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
			if _, err := s.CommandAgentLease(t.Context(), command, member, idleCommand); err != nil {
				t.Error(err)
			}
		})
	}
	workers.Wait()
	if err := s.EndCommandAgentLease(t.Context(), command.Key, "first", now); err != nil {
		t.Fatal(err)
	}
	assertCommandLeaseRows(t, s, now, 1)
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

func idleCommand(string) bool { return false }

func TestCommandLeaseLimitDropsTheOldestIdleRow(t *testing.T) {
	s := testStore(t)
	now := testOptions().Clock()
	book := func(n int, busy func(string) bool) stateport.AgentLease {
		command := commandLeaseFixture(now.Add(time.Duration(n) * time.Millisecond))
		command.ID, command.Key = fmt.Sprint("id-", n), fmt.Sprint("key-", n)
		lease, err := s.CommandAgentLease(t.Context(), command, "member", busy)
		if err != nil {
			t.Fatal(err)
		}
		return lease
	}
	for n := range stateport.AgentLeaseUplinkLimit {
		book(n, idleCommand)
	}
	if lease := book(1000, func(string) bool { return true }); lease.ID != "" {
		t.Fatal("a command took the row of a running one")
	}
	assertCommandLeaseRows(t, s, now, stateport.AgentLeaseUplinkLimit)
	if lease := book(1001, func(key string) bool { return key == "key-0" }); lease.ID != "id-1001" {
		t.Fatalf("no room beside idle rows: %+v", lease)
	}
	rows, err := s.LiveAgentLeases(t.Context(), now)
	if err != nil || len(rows) != stateport.AgentLeaseUplinkLimit {
		t.Fatal(len(rows), err)
	}
	left := map[string]bool{}
	for _, row := range rows {
		left[row.ID] = true
	}
	if !left["id-0"] || left["id-1"] || !left["id-2"] {
		t.Fatal("the busy row or a newer one went instead of the oldest idle one")
	}
}

func TestCommandLeaseMembersAreBounded(t *testing.T) {
	s := testStore(t)
	now := testOptions().Clock()
	last := 3*stateport.AgentLeaseUplinkLimit - 1
	for n := range last + 1 {
		command := commandLeaseFixture(now.Add(time.Duration(n) * time.Second))
		if _, err := s.CommandAgentLease(t.Context(), command, fmt.Sprint(n), idleCommand); err != nil {
			t.Fatal(err)
		}
	}
	lease, err := readCommandLease(t.Context(), s.readers, "command-group", now.Add(time.Duration(last)*time.Second))
	if err != nil || len(lease.Members) != stateport.AgentLeaseUplinkLimit || lease.Members[fmt.Sprint(last)].IsZero() {
		t.Fatal("members kept", len(lease.Members), err)
	}
}

func TestPollingCommandWritesOnceAMinute(t *testing.T) {
	s := testStore(t)
	now := testOptions().Clock()
	for _, step := range []struct{ at, written time.Duration }{{0, 0}, {59 * time.Second, 0}, {time.Minute, time.Minute}, {20 * time.Minute, 20 * time.Minute}} {
		lease, err := s.CommandAgentLease(t.Context(), commandLeaseFixture(now.Add(step.at)), "member", idleCommand)
		if err != nil || lease.ID != "shared" {
			t.Fatalf("request after %s: %+v, %v", step.at, lease, err)
		}
		var expires int64
		if err := s.readers.QueryRowContext(t.Context(), `SELECT expires_at FROM agent_leases`).Scan(&expires); err != nil {
			t.Fatal(err)
		}
		if expires != now.Add(step.written+stateport.AgentLeaseTTL).UnixNano() {
			t.Fatalf("expiry after %s: %s", step.at, time.Unix(0, expires).Sub(now))
		}
	}
}
