package store

import (
	"reflect"
	"testing"

	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestLogRetentionCandidatesFinishOrderAndActiveFence(t *testing.T) {
	s := testStore(t)
	a, _ := accepted(t, s, "admitted-first")
	b, _ := accepted(t, s, "finished-first")
	whole, _ := accepted(t, s, "whole-second")
	missing, _ := accepted(t, s, "missing-finish")
	zero, _ := accepted(t, s, "zero-finish")
	active, _ := accepted(t, s, "running")
	unfinished, _ := accepted(t, s, "collecting")
	for _, r := range []stateport.Run{b, a, whole, unfinished, missing, zero} {
		requireOK(t, s.Finish(t.Context(), stateport.Action{}, stateport.RunUpdate{ID: r.ID, Revision: r.Revision, Status: stepmodel.RunPassed}))
	}
	// Direct setup models both timestamps and a stale handoff on an active run.
	_, err := s.writer.ExecContext(t.Context(), `UPDATE runs SET archive_handoff='fixture' WHERE id IN (?,?,?,?)`, a.ID, b.ID, whole.ID, active.ID)
	requireOK(t, err)
	_, err = s.writer.ExecContext(t.Context(), `UPDATE runs SET summary=json_set(summary,'$.finished_at',?) WHERE id=?`, "2026-01-01T00:00:00.000000002Z", a.ID)
	requireOK(t, err)
	_, err = s.writer.ExecContext(t.Context(), `UPDATE runs SET summary=json_set(summary,'$.finished_at',?) WHERE id=?`, "2026-01-01T00:00:00.000000001Z", b.ID)
	requireOK(t, err)
	_, err = s.writer.ExecContext(t.Context(), `UPDATE runs SET summary=json_set(summary,'$.finished_at',?) WHERE id=?`, "2026-01-01T00:00:00Z", whole.ID)
	requireOK(t, err)
	_, err = s.writer.ExecContext(t.Context(), `UPDATE runs SET archive_handoff='fixture', summary=json_remove(summary,'$.finished_at') WHERE id=?`, missing.ID)
	requireOK(t, err)
	_, err = s.writer.ExecContext(t.Context(), `UPDATE runs SET archive_handoff='fixture', summary=json_set(summary,'$.finished_at','0001-01-01T00:00:00Z') WHERE id=?`, zero.ID)
	requireOK(t, err)
	ids, err := s.LogRetentionCandidates(t.Context())
	requireOK(t, err)
	if !reflect.DeepEqual(ids, []string{whole.ID, b.ID, a.ID}) {
		t.Fatal("not oldest finished first, or active/collecting selected", ids)
	}
	_, err = s.writer.ExecContext(t.Context(), `UPDATE runs SET archive_unknown=1 WHERE id=?`, b.ID)
	requireOK(t, err)
	ids, err = s.LogRetentionCandidates(t.Context())
	requireOK(t, err)
	if !reflect.DeepEqual(ids, []string{whole.ID, a.ID}) {
		t.Fatal("unknown archive selected", ids)
	}
}
