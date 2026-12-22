package store

import (
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestGitRestartCapsOnlyPreviousGitDeadlines(t *testing.T) {
	s := testStore(t)
	now := testOptions().Clock()
	bookRestartLeases(t, s, now)
	if err := s.RecoverGitLeases(t.Context()); err != nil {
		t.Fatal(err)
	}
	rows, err := s.LiveAgentLeases(t.Context(), now.Add(14*time.Minute))
	if err != nil || len(rows) != 4 {
		t.Fatalf("recovered rows: %d, %v", len(rows), err)
	}
	for _, row := range rows {
		assertRestartLeaseExpiry(t, row, now)
	}
	rows, err = s.LiveAgentLeases(t.Context(), now.Add(18*time.Minute))
	if err != nil || len(rows) != 3 {
		t.Fatalf("Git did not expire at last action plus TTL: %d rows, %v", len(rows), err)
	}
	page, err := s.Events(t.Context(), stateport.EventFilter{Limit: 1})
	if err != nil || page.LatestID != 0 {
		t.Fatalf("restart bookkeeping emitted events: latest %d, %v", page.LatestID, err)
	}
}

func bookRestartLeases(t *testing.T, s *Store, now time.Time) {
	t.Helper()
	for _, source := range []string{"git", "cli", "channel", ""} {
		lease := stateport.AgentLease{ID: "id-" + source, Key: "key-" + source, TokenDigest: "digest-" + source,
			Label: model.IssueSession{Owner: "fixture", Agent: "worker"}, Credential: "fixture-key", Source: source,
			Started: now, KeepUntil: now.Add(30 * time.Minute), Action: model.AgentAction{Operation: "ping", At: now}}
		ok, err := s.BookAgentLease(t.Context(), lease.Key, lease, "")
		if err != nil || !ok {
			t.Fatalf("book %q: %v, %v", source, ok, err)
		}
		if source == "git" {
			if err := s.RenewAgentLease(t.Context(), lease, model.AgentAction{Operation: "git fetch", At: now.Add(3 * time.Minute)}); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func assertRestartLeaseExpiry(t *testing.T, row stateport.AgentLeaseObservation, now time.Time) {
	t.Helper()
	want := now.Add(30 * time.Minute)
	if row.Source == "git" {
		want = now.Add(3*time.Minute + stateport.AgentLeaseTTL)
	}
	if !row.ExpiresAt.Equal(want) {
		t.Fatalf("%q expiry = %s, want %s", row.Source, row.ExpiresAt, want)
	}
	if row.Source == "git" && (row.Action.Operation != "git fetch" || !row.Action.At.Equal(now.Add(3*time.Minute))) {
		t.Fatal("recovery changed the last recorded Git action")
	}
}
