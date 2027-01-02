package model

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestNativeCIIssueIsBoundedByConstruction(t *testing.T) {
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	previous := Issue{ID: 42, Revision: 7, Kind: IssueCI, Title: strings.Repeat("<", 30000),
		Body: strings.Repeat("<", 30000), Lock: &IssueLock{Owner: "operator"},
		CreatedAt: at.Add(-time.Hour), Occurrences: 3}
	for _, passed := range []bool{false, true} {
		got := previous.WithCIOutcome(CIIssueOutcome{Repo: "origin/team/repo", Ref: "refs/heads/main", RunID: "native-run", Body: strings.Repeat("<", 30000), Passed: passed, At: at})
		raw, err := json.Marshal(got)
		if err != nil || len(raw) > IssueBytes {
			t.Fatal("native projection can exceed its save budget", len(raw), err)
		}
		if got.ID != 42 || got.Revision != 8 || got.CreatedAt != previous.CreatedAt || !strings.Contains(got.Body, "run_get") || got.Lock != previous.Lock || got.Title != "CI failed" {
			t.Fatal("native projection lost its bounded identity or run remedy")
		}
	}
}

func TestNativeCITitleBoundary(t *testing.T) {
	for _, size := range []int{CITextBytes, CITextBytes + 1} {
		title := strings.Repeat("x", size)
		got := (Issue{Title: title}).WithCIOutcome(CIIssueOutcome{})
		want := title
		if size > CITextBytes {
			want = "CI failed"
		}
		if got.Title != want {
			t.Fatal("wrong retained title at boundary", size)
		}
	}
}

func TestNativeCIBodyBoundary(t *testing.T) {
	for _, size := range []int{CITextBytes, CITextBytes + 1} {
		body := strings.Repeat("x", size)
		got := (Issue{}).WithCIOutcome(CIIssueOutcome{Body: body, RunID: "run-boundary"})
		want := body
		if size > CITextBytes {
			want = "Read run_get run-boundary for the complete failure details."
		}
		if got.Body != want {
			t.Fatal("wrong CI summary at boundary", size)
		}
	}
}

func TestCIOutcomePreservesWorkspace(t *testing.T) {
	issue := Issue{Labels: []string{"verified"}, Milestones: []int64{7}}
	for _, passed := range []bool{false, true} {
		got := issue.WithCIOutcome(CIIssueOutcome{Repo: "origin/team/repo", Passed: passed})
		if len(got.Labels) != 1 || got.Labels[0] != "verified" || len(got.Milestones) == 0 || got.Milestones[0] != 7 {
			t.Fatal(got)
		}
		got.Labels[0] = "changed"
		got.Milestones[0] = 8
		if issue.Labels[0] != "verified" || issue.Milestones[0] != 7 {
			t.Fatal("CI outcome aliases workspace")
		}
	}
}

func TestCIOutcomePreservesReleasedWorker(t *testing.T) {
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	issue := Issue{Lock: &IssueLock{Owner: "operator", Agent: "lane", Host: "node", AcquiredAt: at, ExpiresAt: at.Add(IssueLeaseDuration)}}
	if !issue.Release(at) {
		t.Fatal("fixture did not release its lease")
	}
	for _, passed := range []bool{false, true} {
		got := issue.WithCIOutcome(CIIssueOutcome{Repo: "origin/team/repo", Passed: passed, At: at})
		if got.Lock != nil || !reflect.DeepEqual(got.LastWorker, issue.LastWorker) {
			t.Fatal("CI outcome lost released worker", passed, got.LastWorker)
		}
		got.LastWorker.Agent = "changed"
		*got.LastWorker.EndedAt = at.Add(time.Hour)
		if issue.LastWorker.Agent != "lane" || !issue.LastWorker.EndedAt.Equal(at) {
			t.Fatal("CI outcome aliases released worker")
		}
	}
}

func TestSchedulePreservesOwnerAndNotes(t *testing.T) {
	p := CIIssueOutcome{Repo: "forge/org/app", Ref: "refs/heads/main", RunID: "first", Schedule: "nightly", Origin: "schedule:nightly:.oberth/demo.yaml", At: time.Unix(1, 0), Body: "[Run first](/runs/first) failed"}
	issue := Issue{}.WithCIOutcome(p)
	const notes = "\n\n[reviewer]\nKeep this note.\nOne more line."
	issue.Owner, issue.Body = "operator", issue.Body+notes
	p.RunID, p.Passed, p.Body = "green", true, "[Run green](/runs/green) recovered"
	issue = issue.WithCIOutcome(p)
	if issue.Owner != "operator" || issue.Body != p.Body+notes || issue.State != IssueClosed {
		t.Fatalf("recovery lost human edits: %+v", issue)
	}
	p.RunID, p.Passed, p.Body = "again", false, "[Run again](/runs/again) failed"
	issue = issue.WithCIOutcome(p)
	if issue.Owner != "operator" || issue.Body != p.Body+notes || issue.Occurrences != 2 {
		t.Fatalf("recurrence lost human edits: %+v", issue)
	}
}
