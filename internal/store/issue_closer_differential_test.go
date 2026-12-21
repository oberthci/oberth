package store

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestIssuePageClosersMatchFrozenDetail(t *testing.T) {
	s := testStore(t)
	atomicRepository(t, s)
	v := manualIssue(t, s)
	requireOK(t, s.CloseIssue(t.Context(), stateport.Action{Actor: "invented-closer"}, stateport.IssueClose{ID: v.ID, Revision: v.Revision}))
	v, err := s.Issue(t.Context(), v.ID)
	requireOK(t, err)
	for _, kind := range []string{"manual", "imported", "release", "moved", "reclosed", "ci", "unknown", "open", "no-time", "saved", "empty-release"} {
		t.Run(kind, func(t *testing.T) {
			row := closerScenario(t, s, v, kind)
			tx, err := s.readers.BeginTx(t.Context(), nil)
			requireOK(t, err)
			defer func() { requireOK(t, tx.Rollback()) }()
			want := row
			requireOK(t, frozenReadClosedBy2658(t.Context(), tx, &want))
			got := []model.Issue{row}
			requireOK(t, readPageClosers(t.Context(), tx, got))
			a, err := json.Marshal(got[0])
			requireOK(t, err)
			b, err := json.Marshal(want)
			requireOK(t, err)
			if string(a) != string(b) {
				t.Fatalf("batch closer differs: got %s want %s", a, b)
			}
			detail := row
			requireOK(t, readClosedBy(t.Context(), tx, &detail))
			a, err = json.Marshal(detail)
			requireOK(t, err)
			if string(a) != string(b) {
				t.Fatal("detail closer differs from frozen reader")
			}
		})
	}
}

func closerScenario(t *testing.T, s *Store, row model.Issue, kind string) model.Issue {
	t.Helper()
	switch kind {
	case "imported":
		row.Closer = "source-closer"
	case "release", "empty-release":
		actor := "invented-publisher"
		if kind == "empty-release" {
			actor = ""
		}
		event := model.AgentEvent{Kind: string(model.EventIssueUpdated), At: *row.ClosedAt, IssueID: row.ID, Repo: row.Repo, Upstream: row.Upstream, Summary: "Released; issue closed", Data: json.RawMessage(encode([]model.IssueActivity{{Kind: "delivery", Actor: actor}}))}
		requireOK(t, s.RecordEvents(t.Context(), []stateport.EventWrite{{Dedupe: fmt.Sprint("invented-", kind), Event: event}}))
	case "moved":
		row.Repo = "origin/team/other"
	case "reclosed":
		at := row.ClosedAt.Add(1)
		row.ClosedAt = &at
	case "ci":
		row.ID += 100
		row.Kind = model.IssueCI
	case "unknown":
		row.ID += 100
	case "open":
		row.State = model.IssueOpen
	case "no-time":
		row.ClosedAt = nil
	case "saved":
		row.ClosedBy = "saved-closer"
	}
	return row
}
