package fake

import (
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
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
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	f := NewRuns(func() time.Time { return now })
	repo := "origin/team/repo"
	f.data.issues[1] = model.Issue{ID: 1, Repo: repo, Upstream: "origin", State: model.IssueOpen, Lock: &model.IssueLock{Owner: "operator", Agent: "worker", AcquiredAt: now.Add(-27 * time.Hour), ExpiresAt: now.Add(-25 * time.Hour)}}
	run := stateport.Run{RunSummary: stepmodel.RunSummary{ID: "run", Repo: repo, Ref: "refs/heads/fix/1-work", CreatedAt: now.Add(-26 * time.Hour), Status: stepmodel.RunRunning}, Origin: model.RunOrigin{RunCause: model.RunCause{Actor: "operator", Trigger: model.TriggerBranch}}}
	f.SeedRun(run)
	q := stateport.AssistStatsFilter{Repositories: []string{repo}, Since: now.Add(-7 * 24 * time.Hour), Until: now.Add(-age)}
	live, err := f.AssistStats(t.Context(), q)
	if err != nil || live.Claims == nil || live.Claims.LiveBySource["run"] != 1 {
		t.Fatal("run did not keep expired lease alive", live.Claims, err)
	}
	run.Status, run.FinishedAt = stepmodel.RunPassed, new(now.Add(-age))
	f.SeedRun(run)
	q.Until = now
	got, err := f.AssistStats(t.Context(), q)
	want := 0
	if age <= 24*time.Hour {
		want = 1
	}
	if err != nil || got.Claims == nil || got.Claims.LiveBySource["run"] != 0 || got.Claims.EndedUnrenewed24h != want {
		t.Fatalf("claim ended %s ago, timer expired 25h ago: %+v %v; want %d", age, got.Claims, err, want)
	}
	run.FinishedAt = nil
	f.SeedRun(run)
	unknown, err := f.AssistStats(t.Context(), q)
	if err != nil || unknown.Claims != nil {
		t.Fatal("missing completion must expose unknown claims", unknown.Claims, err)
	}
	if len(f.Audits()) != 0 {
		t.Fatal("stats wrote audit")
	}
}
