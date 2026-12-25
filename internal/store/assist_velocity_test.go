package store

import (
	"encoding/json"
	"fmt"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"reflect"
	"testing"
	"time"
)

func TestAssistVelocityClaimsSnapshotAndScope(t *testing.T) {
	s := testStore(t)
	now := s.options.Clock()
	repo := seedVelocityClaims(t, s, now)
	parked := manualIssue(t, s)
	acceptClaim(t, s, claimBatch(parked, "parked", "lane"), fmt.Sprintf("#%d claimed for 60m", parked.ID))
	before := independentHead(t, s.readers)
	for _, scope := range [][]string{{repo}, {}} {
		got, err := s.AssistStats(t.Context(), stateport.AssistStatsFilter{Since: now.Add(-7 * 24 * time.Hour), Until: now, Repositories: scope})
		requireOK(t, err)
		raw, err := json.Marshal(got)
		requireOK(t, err)
		var wire struct {
			Claims *struct {
				Live  map[string]int `json:"live_by_source"`
				Ended int            `json:"ended_unrenewed_24h"`
			} `json:"claims"`
		}
		requireOK(t, json.Unmarshal(raw, &wire))
		want := map[string]int{"push": 1, "run": 1, "explicit": 1}
		ended := 1
		if len(scope) == 0 {
			want = map[string]int{"push": 0, "run": 0, "explicit": 0}
			ended = 0
		}
		if wire.Claims == nil || !reflect.DeepEqual(wire.Claims.Live, want) || wire.Claims.Ended != ended {
			t.Fatal("claims need scoped lease evidence, not sessions", string(raw))
		}
	}
	if independentHead(t, s.readers) != before {
		t.Fatal("statistics wrote state")
	}
}

func seedVelocityClaims(t *testing.T, s *Store, now time.Time) string {
	t.Helper()
	run, _ := accepted(t, s, "live-claim-run")
	for _, kind := range []string{"explicit", "run", "expired", "old", "released", "migrated", "hidden"} {
		issue := manualIssue(t, s)
		lock := model.IssueLock{Owner: "operator", Agent: kind, AcquiredAt: now.Add(-3 * time.Hour), ExpiresAt: now.Add(time.Hour)}
		switch kind {
		case "run":
			lock.ExpiresAt = now.Add(-time.Hour)
			_, err := s.writer.ExecContext(t.Context(), `UPDATE runs SET ref=?,origin=json_set(origin,'$.actor','operator','$.trigger','branch') WHERE id=?`, fmt.Sprintf("refs/heads/fix/%d-work", issue.ID), run.ID)
			requireOK(t, err)
		case "expired":
			lock.ExpiresAt = now.Add(-time.Minute)
		case "old":
			lock.ExpiresAt = now.Add(-25 * time.Hour)
		case "released":
			lock.EndedAt = new(now.Add(-time.Minute))
		case "migrated":
			lock.Migrated = true
			lock.ExpiresAt = now.Add(-time.Minute)
		case "hidden":
			_, err := s.writer.ExecContext(t.Context(), `UPDATE issues SET repo='hidden/team/repo',upstream='hidden' WHERE id=?`, issue.ID)
			requireOK(t, err)
		}
		released := kind == "released"
		_, err := s.writer.ExecContext(t.Context(), `INSERT INTO issue_leases(issue_id,value,released,observed) VALUES(?,?,?,?)`, issue.ID, encode(lock), released, true)
		requireOK(t, err)
	}
	return run.Repo
}

func TestAssistVelocityDurableRunBaseline(t *testing.T) {
	s := testStore(t)
	now := s.options.Clock()
	for i, minutes := range []int{2, 10, 20} {
		r, _ := accepted(t, s, fmt.Sprintf("baseline-%d", i))
		// Assistance availability alone must not exclude an ordinary evidence run.
		_, err := s.writer.ExecContext(t.Context(), `UPDATE runs SET status='passed',origin=json_set(origin,'$.assist_requested',json(?)),summary=json_set(summary,'$.status','passed','$.started_at',?,'$.finished_at',?) WHERE id=?`, encode(i != 1), now.Add(-time.Duration(minutes)*time.Minute).Format(time.RFC3339Nano), now.Format(time.RFC3339Nano), r.ID)
		requireOK(t, err)
	}
	got, err := s.AssistStats(t.Context(), stateport.AssistStatsFilter{Since: now.Add(-time.Hour), Until: now.Add(time.Second), Repositories: []string{"origin/team/repo"}})
	requireOK(t, err)
	raw, err := json.Marshal(got)
	requireOK(t, err)
	var wire struct {
		Totals struct {
			Median *float64 `json:"median_run_minutes"`
		} `json:"totals"`
	}
	requireOK(t, json.Unmarshal(raw, &wire))
	if wire.Totals.Median == nil || *wire.Totals.Median != 10 {
		t.Fatal("baseline median lost completed ordinary runs", string(raw))
	}
}
