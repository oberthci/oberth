package store

import (
	"fmt"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

type scheduledCase struct{ entry, file string }

func (c scheduledCase) accept(t *testing.T, s *Store, n int) stateport.Run {
	entry, file := c.entry, c.file
	t.Helper()
	source, input := accepted(t, s, fmt.Sprintf("source-%d", n))
	parent, err := nativebinding.CronName(source.RepositoryID, entry)
	requireOK(t, err)
	view := input.Prepared.View()
	view.RunID, view.ScheduleEntry, view.Trigger = fmt.Sprintf("%s-%d", parent, n), entry, model.TriggerSchedule
	view.SelectedFile, view.ScheduleFileSet = file, true
	view.Plan.Notify.IssueOnFailure = true
	input.Prepared, err = admissioncontract.Seal(view)
	requireOK(t, err)
	input.Request.Trigger, input.Request.ScheduleEntry, input.Request.RequestedFile = view.Trigger, entry, file
	input.Request.ReceiveID = "schedule/" + view.RunID
	input.Child = &nativebinding.ChildBinding{
		Run: nativebinding.RunBinding{RunID: view.RunID, RepositoryID: source.RepositoryID, Ref: view.Ref, Trigger: string(view.Trigger),
			Revision: sourcecontract.Revision{Repository: source.Repo, Commit: *source.CommitSHA}, Identity: input.Prepared.View().Digest,
			SpecSHA256: input.Prepared.View().SpecDigest, Workflow: nativebinding.Object{Namespace: "runs", Name: view.RunID, UID: "uid-" + view.RunID}},
		Parent: nativebinding.Object{Namespace: "runs", Name: parent, UID: "parent-uid"}, ScheduleEntry: entry, CreatedAt: s.options.Clock()}
	run, err := acceptForTest(t.Context(), s, input)
	requireOK(t, err)
	return run
}

func checkNightSummary(t *testing.T, v model.Issue, first stateport.Run) {
	t.Helper()
	if !strings.Contains(v.Body, first.ID) || !strings.Contains(v.Body, "visit") || strings.Contains(v.Body, "private-node") {
		t.Fatal("missing or unsafe failure summary", v.Body)
	}
}

func TestScheduleProjectionSeparateAndDurable(t *testing.T) {
	s := testStore(t)
	ctx := t.Context()
	action := stateport.Action{Actor: "observer"}
	const file = ".oberth/night.yaml"
	night := func(n int) stateport.Run { return (scheduledCase{"demo", file}).accept(t, s, n) }
	finish := func(r stateport.Run, status stepmodel.RunStatus) {
		t.Helper()
		u := stateport.RunUpdate{ID: r.ID, Revision: r.Revision, ProjectCI: true, Status: status}
		if status == stepmodel.RunFailed {
			u.Failure = &stepmodel.FailureRecord{Class: stepmodel.FailureAuthor, Step: "visit", Name: "visit", NodeID: "private-node", Retry: stepmodel.RetryHint{Action: stepmodel.RetryNone}}
		}
		requireOK(t, s.Finish(ctx, action, u))
	}
	first := night(1)
	finish(first, stepmodel.RunFailed)
	issue := func() model.Issue {
		t.Helper()
		v, err := s.Issue(ctx, 1)
		requireOK(t, err)
		return v
	}
	checkNightSummary(t, issue(), first)
	finish(night(2), stepmodel.RunFailed)
	finish((scheduledCase{"other", file}).accept(t, s, 3), stepmodel.RunFailed)
	finish((scheduledCase{"demo", ".oberth/other.yaml"}).accept(t, s, 4), stepmodel.RunPassed)
	main, _ := accepted(t, s, "branch")
	finish(main, stepmodel.RunPassed)
	if v := issue(); v.State != model.IssueOpen || v.Occurrences != 2 {
		t.Fatal("crossed issue scopes", v)
	}
	late := night(5)
	green := night(6)
	finish(green, stepmodel.RunPassed)
	s = reopenRunExportFixture(t, s)
	requireOK(t, s.ProjectCI(ctx, action, first.ID))
	finish(late, stepmodel.RunFailed)
	if v := issue(); v.State != model.IssueClosed || v.CIWorkID != green.ID || !strings.Contains(v.Body, green.ID) {
		t.Fatal("wrong recovery", v)
	}
	finish(night(7), stepmodel.RunFailed)
	if v := issue(); v.State != model.IssueOpen || v.Occurrences != 3 {
		t.Fatal("wrong recurrence", v)
	}
	events, err := s.Events(ctx, stateport.EventFilter{Repositories: []string{first.Repo}, Kinds: []model.EventKind{model.EventIssueUpdated}, Limit: 20})
	requireOK(t, err)
	if len(events.Events) != 5 {
		t.Fatal("wrong number of schedule notices", len(events.Events))
	}
}

func TestSkippedNightVisibleOutsidePassedToday(t *testing.T) {
	s := testStore(t)
	r := (scheduledCase{"demo", ".oberth/night.yaml"}).accept(t, s, 1)
	ctx := t.Context()
	requireOK(t, s.Finish(ctx, stateport.Action{}, stateport.RunUpdate{ID: r.ID, Revision: r.Revision, Status: stepmodel.RunPassed, ScheduleSkipped: true, Reason: "Skipped by workflow"}))
	for _, query := range []string{"", r.ID} {
		f := stateport.RunListFilter{RunFilter: stateport.RunFilter{Limit: 20}, Words: query, TodaySince: r.CreatedAt.Add(-1)}
		held := func(stateport.Run) bool { return false }
		page, err := s.ReadRunList(ctx, f, nil, held)
		requireOK(t, err)
		if len(page.Runs) == 0 || !page.Runs[0].ScheduleSkipped || page.Runs[0].DisplayReason != "Skipped by workflow" || page.Counts.Views["passed-today"] != 0 {
			t.Fatal("skipped night counted as success or hidden", page.Counts)
		}
		f.View = "passed-today"
		passed, err := s.ReadRunList(ctx, f, nil, held)
		requireOK(t, err)
		if len(passed.Runs) != 0 {
			t.Fatal("passed-today included skipped night")
		}
	}
}
