package service_test

import (
	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"strings"
	"testing"
)

func TestIssueAppendHeaderOmitsHost(t *testing.T) {
	for _, tc := range []struct{ name, agent, host, header string }{
		{"agent label", "review-lane", "build-node", "[review-lane · unverified]"},
		{"identity fallback", "", "build-node", "[worker]"},
		{"empty host", "", "", "[worker]"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := people(t)
			v := createTask(t, p, "origin", "Original description")
			call, err := p.f.s.PrepareIssueAppend(t.Context(), workerCaller(), apicontract.IssueAppendArgs{
				ID: v.ID, Agent: tc.agent, Host: tc.host, Text: "Progress note",
			})
			result, err := execute(t.Context(), call, err)
			want := v.Body + "\n\n" + tc.header + "\nProgress note"
			if err != nil || result.Issue.Body != want || result.AppendedBytes != len("Progress note") {
				t.Fatalf("append = %+v, %v", result.Issue, err)
			}
			stored, err := p.state.Issue(t.Context(), v.ID)
			if err != nil || stored.Body != want {
				t.Fatalf("stored body = %q, %v", stored.Body, err)
			}
		})
	}
}

func TestManualIssueChangesEmitIssueUpdated(t *testing.T) {
	t.Parallel()
	p := people(t)
	p.f.c.Events = p.state
	p.f.restart(t)
	issue := createTask(t, p, "origin", "body")
	call, err := p.f.s.PrepareIssueUpdate(t.Context(), adminCaller(), apicontract.IssueUpdateArgs{ID: issue.ID, Title: new("edited")})
	if _, err = execute(t.Context(), call, err); err != nil {
		t.Fatal(err)
	}
	appendCall, err := p.f.s.PrepareIssueAppend(t.Context(), adminCaller(), apicontract.IssueAppendArgs{ID: issue.ID, Text: "\nProgress note"})
	if _, err = execute(t.Context(), appendCall, err); err != nil {
		t.Fatal(err)
	}
	wait, err := p.f.s.PrepareEventsWait(t.Context(), adminCaller(), apicontract.EventsWaitArgs{AfterID: new(int64(0)), Kinds: []string{"issue.updated"}, TimeoutS: 1})
	page, err := execute(t.Context(), wait, err)
	if err != nil || page.TimedOut || len(page.Events) != 3 {
		t.Fatal("issue changes did not reach waiter", page, err)
	}
	want := []string{"issue created", "issue updated", "issue updated"}
	for i, e := range page.Events {
		if e.Kind != string(model.EventIssueUpdated) || e.RunID != "" || e.Summary != want[i] {
			t.Fatal("issue announced as another fact", e)
		}
	}
	assertIssueCreationActivity(t, p, issue.ID)
}

func assertIssueCreationActivity(t *testing.T, p *peopleFixture, id int64) {
	t.Helper()
	get, err := p.f.s.PrepareIssueGet(t.Context(), adminCaller(), apicontract.IssueGetArgs{ID: id, Activity: "all"})
	got, err := execute(t.Context(), get, err)
	if err != nil {
		t.Fatal(err)
	}
	summaries := map[string]int{}
	for _, row := range got.Activity {
		summaries[row.Summary]++
	}
	if summaries["issue created"] != 1 || summaries["issue updated"] != 1 || summaries["Progress note"] != 1 {
		t.Fatal("issue activity did not distinguish creation, editing and appending", got.Activity)
	}
}

func TestIssueAllActivityIncludesNotesStatusAndLockWithinScope(t *testing.T) {
	p := people(t)
	v := evidenceIssue(t, p, repository)
	update, err := p.f.s.PrepareIssueUpdate(t.Context(), workerCaller(), apicontract.IssueUpdateArgs{ID: v.ID, Title: new("renamed")})
	if _, err := execute(t.Context(), update, err); err != nil {
		t.Fatal(err)
	}
	appendCall, err := p.f.s.PrepareIssueAppend(t.Context(), workerCaller(), apicontract.IssueAppendArgs{ID: v.ID, Text: "\nA recorded progress note"})
	if _, err := execute(t.Context(), appendCall, err); err != nil {
		t.Fatal(err)
	}
	lock, err := p.f.s.PrepareIssueLock(t.Context(), workerCaller(), apicontract.IssueLockArgs{ID: v.ID})
	if _, err := execute(t.Context(), lock, err); err != nil {
		t.Fatal(err)
	}
	get, err := p.f.s.PrepareIssueGet(t.Context(), workerCaller(), apicontract.IssueGetArgs{ID: v.ID, Activity: "all"})
	got, err := execute(t.Context(), get, err)
	if err != nil {
		t.Fatal(err)
	}
	kinds := map[string]bool{}
	for _, row := range got.Activity {
		kinds[row.Kind] = true
		if strings.Contains(row.Summary, "\n") || len([]rune(row.Status)) > 40 {
			t.Fatal(row)
		}
	}
	for _, kind := range []string{"issue", "note", "holder"} {
		if !kinds[kind] {
			t.Fatal("missing issue history", kind, got.Activity)
		}
	}
	// The prepared read rechecks issue authority, including its activity.
	p.f.store.Actors[workerCaller().Actor.Fingerprint] = actor.Actor{Identity: "worker", Fingerprint: workerCaller().Actor.Fingerprint, Scope: []string{"private"}}
	if _, err := get(t.Context()); err == nil {
		t.Fatal("activity survived scope revocation")
	}
}

func TestIssueAllActivityKeepsLargeSourceHistoryReadable(t *testing.T) {
	p := people(t)
	history := make([]model.IssueHistory, 20)
	for i := range history {
		history[i] = model.IssueHistory{Kind: "comment", At: p.f.c.Now(), Author: "source editor", Text: strings.Repeat("long note ", 500)}
	}
	v, err := p.f.c.People.Issues.CreateIssue(t.Context(), stateport.Action{Actor: "worker"}, model.Issue{Title: "Imported work", Body: "Complete description", Kind: model.IssueManual, Upstream: "origin", History: history})
	if err != nil {
		t.Fatal(err)
	}
	get, err := p.f.s.PrepareIssueGet(t.Context(), workerCaller(), apicontract.IssueGetArgs{ID: v.ID, Activity: "all"})
	got, err := execute(t.Context(), get, err)
	if err != nil {
		t.Fatal(err)
	}
	if got.Body != v.Body || len(got.Activity) != len(history) || got.History[0].Text != history[0].Text {
		t.Fatal("source content changed", got)
	}
	for _, row := range got.Activity {
		if len([]rune(row.Summary)) > 120 {
			t.Fatal("unbounded history preview")
		}
	}
}

func TestIssueAllActivityRecordsLeaseHolderChangesOnly(t *testing.T) {
	p := people(t)
	v := evidenceIssue(t, p, repository)
	// Lock, renew, release: the renewal keeps the holder, so it adds no history row.
	for _, q := range []apicontract.IssueLockArgs{{ID: v.ID}, {ID: v.ID}, {ID: v.ID, Release: true}} {
		lock, err := p.f.s.PrepareIssueLock(t.Context(), workerCaller(), q)
		if _, err := execute(t.Context(), lock, err); err != nil {
			t.Fatal(err)
		}
	}
	get, err := p.f.s.PrepareIssueGet(t.Context(), workerCaller(), apicontract.IssueGetArgs{ID: v.ID, Activity: "all"})
	got, err := execute(t.Context(), get, err)
	if err != nil {
		t.Fatal(err)
	}
	var summaries []string
	for _, row := range got.Activity {
		summaries = append(summaries, row.Kind+": "+row.Summary)
	}
	if strings.Join(summaries, " | ") != "holder: Holder: none | holder: Holder: worker" {
		t.Fatal("lease history is not exactly the holder changes", summaries)
	}
}
