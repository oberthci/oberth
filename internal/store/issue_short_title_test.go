package store

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestIssueShortTitleDurableWritersAndSearch(t *testing.T) {
	s := testStore(t)
	a := stateport.Action{Actor: "operator"}
	var input model.Issue
	requireOK(t, json.Unmarshal([]byte(`{"kind":"manual","title":"Complete invented task","short_title":"Brief invented name","body":"Description"}`), &input))
	v, err := s.CreateIssue(t.Context(), a, input)
	requireOK(t, err)
	assertShortTitle(t, v, "Brief invented name")
	var patch model.IssuePatch
	requireOK(t, json.Unmarshal([]byte(`{"short_title":"Compact replacement"}`), &patch))
	patch.ID = v.ID
	patch.ExpectedRevision = &v.Revision
	v, err = s.UpdateIssue(t.Context(), a, patch)
	requireOK(t, err)
	assertShortTitle(t, v, "Compact replacement")
	got, err := s.Issue(t.Context(), v.ID)
	requireOK(t, err)
	assertShortTitle(t, got, "Compact replacement")
	for _, q := range []string{"Complete invented", "Compact replacement"} {
		page, e := s.Issues(t.Context(), nil, model.IssueFilter{Query: q, Limit: 50})
		requireOK(t, e)
		if len(page) != 1 || page[0].ID != v.ID {
			t.Fatalf("search %q missed authored name", q)
		}
	}
	patch.ExpectedRevision = new(int64(1))
	if _, err = s.UpdateIssue(t.Context(), a, patch); err == nil {
		t.Fatal("stale revision accepted")
	}
	patch.ExpectedRevision = &v.Revision
	requireOK(t, json.Unmarshal([]byte(`{"short_title":""}`), &patch))
	v, err = s.UpdateIssue(t.Context(), a, patch)
	requireOK(t, err)
	assertShortTitle(t, v, "")
	if v.Title != "Complete invented task" {
		t.Fatal("full title changed")
	}
}

func assertShortTitle(t *testing.T, v model.Issue, want string) {
	t.Helper()
	raw, err := json.Marshal(v)
	requireOK(t, err)
	var fields map[string]any
	requireOK(t, json.Unmarshal(raw, &fields))
	got, _ := fields["short_title"].(string)
	if got != want {
		t.Fatalf("short_title=%q want %q", got, want)
	}
}

func TestIssueShortTitleRefusesLongAndMultiline(t *testing.T) {
	s := testStore(t)
	for _, value := range []string{strings.Repeat("界", 61), "first\nsecond", " ", "tab\tname", "line\u2028next"} {
		raw, _ := json.Marshal(map[string]string{"kind": "manual", "title": "Invented task", "short_title": value})
		var v model.Issue
		requireOK(t, json.Unmarshal(raw, &v))
		if _, err := s.CreateIssue(t.Context(), stateport.Action{Actor: "operator"}, v); err == nil {
			t.Fatalf("accepted invalid short title %q", value)
		}
	}
}

func TestIssueShortTitleAuditAndActivity(t *testing.T) {
	s := testStore(t)
	v, err := s.CreateIssue(t.Context(), stateport.Action{Actor: "operator"}, model.Issue{Kind: model.IssueManual, Title: "Full invented task"})
	requireOK(t, err)
	_, before, err := s.Audit(t.Context(), 0, 100)
	requireOK(t, err)
	action := stateport.Action{Actor: "operator", Events: []stateport.EventWrite{{Dedupe: "compact-edit", Event: model.AgentEvent{Kind: "issue.updated", At: v.UpdatedAt, Summary: "Issue updated"}}}}
	got, err := s.UpdateIssue(t.Context(), action, model.IssuePatch{ID: v.ID, ExpectedRevision: &v.Revision, ShortTitle: new("Brief name")})
	requireOK(t, err)
	_, after, err := s.Audit(t.Context(), 0, 100)
	requireOK(t, err)
	page, err := s.Events(t.Context(), stateport.EventFilter{Limit: 100})
	requireOK(t, err)
	if got.Revision != v.Revision+1 || got.Title != v.Title || after.ID != before.ID+1 || len(page.Events) != 1 || page.Events[0].IssueID != v.ID {
		t.Fatal("short title edit lost revision, audit or activity")
	}
	rows := stateport.IssueEventActivity(page.Events[0])
	if len(rows) != 1 || rows[0].Summary != "Issue updated" {
		t.Fatal("short title edit lost public activity", rows)
	}
}

func TestIssueShortTitleSearchPreservesTitleBodyPhrase(t *testing.T) {
	s := testStore(t)
	a := stateport.Action{Actor: "operator"}
	v, err := s.CreateIssue(t.Context(), a, model.Issue{Kind: model.IssueManual, Title: "Full invented task", Body: "Description"})
	requireOK(t, err)
	for _, short := range []string{"", "Compact name", ""} {
		raw, err := json.Marshal(map[string]any{"id": v.ID, "short_title": short})
		requireOK(t, err)
		var patch model.IssuePatch
		requireOK(t, json.Unmarshal(raw, &patch))
		v, err = s.UpdateIssue(t.Context(), a, patch)
		requireOK(t, err)
		rows, err := s.Issues(t.Context(), nil, model.IssueFilter{Query: "task Description", Limit: 50})
		requireOK(t, err)
		if len(rows) != 1 || rows[0].ID != v.ID {
			t.Fatal("short title changed an existing title/body phrase match")
		}
	}
}
