package store

import (
	"encoding/json"
	"testing"

	"github.com/oberthci/oberth/internal/stateport"
)

func TestCancelOpenOfferAuditAtomic(t *testing.T) {
	s, r := assistFixture(t)
	requireOK(t, s.Assist(t.Context(), stateport.Action{}, offerIntent(r)))
	before := databaseContents(t, s.readers)
	execute(t, s.writer, `CREATE TRIGGER reject_cancel BEFORE INSERT ON audit WHEN NEW.action='run.cancel' BEGIN SELECT RAISE(ABORT,'injected cancel failure'); END`)
	a := stateport.Action{Actor: "operator"}
	q := stateport.RunCancellation{ID: r.ID, Revision: r.Revision}
	if _, err := s.Cancel(t.Context(), a, q); err == nil {
		t.Fatal("cancellation ignored injected failure")
	}
	if got := databaseContents(t, s.readers); got != before {
		t.Fatal("failed cancellation kept offer receipt or control mutation")
	}
	execute(t, s.writer, `DROP TRIGGER reject_cancel`)
	_, err := s.Cancel(t.Context(), a, q)
	requireOK(t, err)
	var raw string
	requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT details FROM audit WHERE action='run.cancel' AND resource_id=?`, r.ID).Scan(&raw))
	var details struct {
		HoldsOpen int `json:"holds_open"`
	}
	requireOK(t, json.Unmarshal([]byte(raw), &details))
	if details.HoldsOpen != 1 {
		t.Fatal("cancel audit lost open-hold snapshot", raw)
	}
}
