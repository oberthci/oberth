package store

import (
	"fmt"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"testing"
	"time"
)

func TestAssistClaimRunBackedEndTime(t *testing.T) {
	for _, age := range []time.Duration{23 * time.Hour, 24 * time.Hour, 24*time.Hour + time.Nanosecond} {
		t.Run(age.String(), func(t *testing.T) {
			checkAssistClaimRunBackedEndTime(t, age)
		})
	}
}

func checkAssistClaimRunBackedEndTime(t *testing.T, age time.Duration) {
	t.Helper()
	s := testStore(t)
	now := s.options.Clock()
	run, _ := accepted(t, s, "claim-end")
	issue := manualIssue(t, s)
	lock := model.IssueLock{Owner: "operator", Agent: "worker", AcquiredAt: now.Add(-27 * time.Hour), ExpiresAt: now.Add(-25 * time.Hour)}
	_, err := s.writer.ExecContext(t.Context(), `INSERT INTO issue_leases(issue_id,value,released,observed) VALUES(?,?,0,1)`, issue.ID, encode(lock))
	requireOK(t, err)
	_, err = s.writer.ExecContext(t.Context(), `UPDATE runs SET ref=?,origin=json_set(origin,'$.actor','operator','$.trigger','branch'),summary=json_set(summary,'$.created_at',?) WHERE id=?`, fmt.Sprintf("refs/heads/fix/%d-work", issue.ID), now.Add(-26*time.Hour).Format(time.RFC3339Nano), run.ID)
	requireOK(t, err)
	q := stateport.AssistStatsFilter{Repositories: []string{run.Repo}, Since: now.Add(-7 * 24 * time.Hour), Until: now.Add(-age)}
	before := independentHead(t, s.readers)
	live, err := s.AssistStats(t.Context(), q)
	requireOK(t, err)
	if live.Claims == nil || live.Claims.LiveBySource["run"] != 1 {
		t.Fatal("run did not keep expired lease alive", live.Claims)
	}
	if independentHead(t, s.readers) != before {
		t.Fatal("stats wrote state")
	}
	_, err = s.writer.ExecContext(t.Context(), `UPDATE runs SET status='passed',summary=json_set(summary,'$.status','passed','$.finished_at',?) WHERE id=?`, now.Add(-age).Format(time.RFC3339Nano), run.ID)
	requireOK(t, err)
	q.Until = now
	before = independentHead(t, s.readers)
	got, err := s.AssistStats(t.Context(), q)
	requireOK(t, err)
	want := 0
	if age <= 24*time.Hour {
		want = 1
	}
	if got.Claims == nil || got.Claims.LiveBySource["run"] != 0 || got.Claims.EndedUnrenewed24h != want {
		t.Fatalf("claim ended %s ago, timer expired 25h ago: %+v; want %d", age, got.Claims, want)
	}
	if independentHead(t, s.readers) != before {
		t.Fatal("stats wrote state")
	}
	_, err = s.writer.ExecContext(t.Context(), `UPDATE runs SET summary=json_remove(summary,'$.finished_at') WHERE id=?`, run.ID)
	requireOK(t, err)
	unknown, err := s.AssistStats(t.Context(), q)
	requireOK(t, err)
	if unknown.Claims != nil {
		t.Fatal("missing completion must expose unknown claims", unknown.Claims)
	}
}
