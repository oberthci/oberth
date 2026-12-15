package contracttest

import (
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

// listedIssue is one imported record; its age at the read decides staleness
// under the 24h general and 2h active windows of listWindows.
type listedIssue struct {
	id       int64
	upstream string
	repo     string
	state    model.IssueState
	status   model.IssueWorkStatus
	age      time.Duration
	title    string
}

func listedIssues() []listedIssue {
	return []listedIssue{
		{1, "origin", administrativeRepo, model.IssueOpen, model.IssueWorkStatus(""), 30 * time.Hour, "old task"},
		{2, "origin", administrativeRepo, model.IssueOpen, model.IssueWorkStatus(""), time.Hour, "fresh task"},
		{3, "origin", administrativeRepo, model.IssueOpen, model.IssueWorkStatus(""), 3 * time.Hour, "silent needle"},
		{4, "origin", administrativeRepo, model.IssueOpen, model.IssueWorkStatus(""), time.Hour, "busy task"},
		{5, "origin", "", model.IssueOpen, model.IssueWaiting, 25 * time.Hour, "waiting task"},
		{6, "origin", "", model.IssueOpen, model.IssueReview, 24 * time.Hour, "review at the window"},
		{7, "origin", "", model.IssueClosed, model.IssueWorkStatus(""), 48 * time.Hour, "closed task"},
		{8, "other", "", model.IssueOpen, model.IssueWorkStatus(""), 30 * time.Hour, "foreign needle"},
		{9, "other", "", model.IssueClosed, model.IssueReview, time.Hour, "foreign closed"},
		{10, "origin", "", model.IssueOpen, model.IssueWorkStatus(""), 24*time.Hour - time.Millisecond, "just inside the window"},
	}
}

// importListedIssues saves the records with source timestamps in another
// zone, so the store compares instants rather than text.
func importListedIssues(t *testing.T, f AdministrationFixture) {
	t.Helper()
	now := f.Now()
	records := []model.IssueImportRecord{}
	for _, v := range listedIssues() {
		at := now.Add(-v.age).In(time.FixedZone("source", 2*3600))
		record := model.IssueImportRecord{ID: v.id, Upstream: v.upstream, Repo: v.repo, Title: v.title, State: v.state, CreatedAt: at, UpdatedAt: at,
			Author: "source author", Kind: model.IssueManual, WorkStatus: v.status, WaitingReason: "Needs input", Occurrences: 1}
		if v.state == model.IssueClosed {
			record.ClosedAt = &at
		}
		records = append(records, record)
	}
	admin := stateport.Action{Actor: "administrator", Caller: actor.Actor{Identity: "administrator", Admin: true}}
	_, err := f.Port.ImportIssues(t.Context(), admin, stateport.IssueImport{Records: records, FileSHA256: strings.Repeat("c", 64)})
	mustRun(t, err)
}

func listIssues(t *testing.T, f AdministrationFixture, upstream string, q model.IssueFilter) stateport.IssuePage {
	t.Helper()
	if q.Limit == 0 {
		q.Limit = 3
	}
	page, err := f.Port.ScopedIssues(t.Context(), stateport.IssueScope{Upstreams: []string{upstream}}, q)
	mustRun(t, err)
	return page
}

func pageIDs(page stateport.IssuePage) []int64 {
	ids := []int64{}
	for _, v := range page.Issues {
		ids = append(ids, v.ID)
	}
	return ids
}

func checkIssueListCounts(t *testing.T, f AdministrationFixture) {
	importListedIssues(t, f)
	for _, upstream := range []string{"origin", "other"} {
		all := listIssues(t, f, upstream, model.IssueFilter{State: "all", Limit: 20})
		want := model.IssueCounts{}
		for _, v := range all.Issues {
			want.CountIssue(v.View, v.Delivery, 1)
			want.CountPriority(v.View, v.Priority, 1)
		}
		if !reflect.DeepEqual(all.Counts, want) {
			t.Fatalf("totals differ from list: %+v %+v", all.Counts, want)
		}
		for _, view := range []string{"working", "review", "blocked", "idle", "merged", "backlog", "closed"} {
			page := listIssues(t, f, upstream, model.IssueFilter{State: "all", View: view, Limit: 20})
			if page.Total != all.Counts.Views[view] {
				t.Fatalf("%s total %d count %d", view, page.Total, all.Counts.Views[view])
			}
			for _, v := range page.Issues {
				if v.View != view {
					t.Fatal("wrong view", v.View)
				}
			}
		}
	}
}

func checkIssueListPaging(t *testing.T, f AdministrationFixture) {
	importListedIssues(t, f)
	for _, test := range []struct {
		name          string
		filter        model.IssueFilter
		ids           []int64
		total, offset int
	}{
		{"first page", model.IssueFilter{State: "open"}, []int64{10, 6, 5}, 7, 0},
		{"older", model.IssueFilter{State: "open", Before: 5}, []int64{4, 3, 2}, 7, 3},
		{"oldest", model.IssueFilter{State: "open", Before: 2}, []int64{1}, 7, 6},
		{"newer from the oldest", model.IssueFilter{State: "open", After: 1}, []int64{4, 3, 2}, 7, 3},
		{"newer from the middle", model.IssueFilter{State: "open", After: 4}, []int64{10, 6, 5}, 7, 0},
		{"newer reaches the newest", model.IssueFilter{State: "open", After: 5}, []int64{10, 6}, 7, 0},
		{"past the oldest", model.IssueFilter{State: "open", Before: 1}, []int64{}, 7, 7},
		{"past the newest", model.IssueFilter{State: "open", After: 10}, []int64{}, 7, 0},
		{"work status", model.IssueFilter{State: "open", WorkStatus: "backlog"}, []int64{10, 4, 3}, 5, 0},
		{"all states", model.IssueFilter{State: "all", Before: 7}, []int64{6, 5, 4}, 8, 2},
	} {
		page := listIssues(t, f, "origin", test.filter)
		if !slices.Equal(pageIDs(page), test.ids) || page.Total != test.total || page.Offset != test.offset {
			t.Errorf("%s: ids %v total %d offset %d, want %v %d %d", test.name, pageIDs(page), page.Total, page.Offset, test.ids, test.total, test.offset)
		}
	}
	if _, err := f.Port.ScopedIssues(t.Context(), stateport.IssueScope{Upstreams: []string{"origin"}}, model.IssueFilter{Limit: 3, Before: 5, After: 1}); err == nil {
		t.Fatal("both cursors accepted")
	}
}
