package store

import "testing"

func TestMigratedAssistanceConstraints(t *testing.T) {
	path, fixture := migrationFixturePath(t, 22)
	s, err := Open(t.Context(), path, testOptions())
	requireOK(t, err)
	defer func() { requireOK(t, s.Close()) }()
	assertMigrationRecords(t, s, fixture)
	row := []any{fixture.Run.ID, 4, "", "root-fixer", "workflow-fixture", "added-root", "pod-root", 1, "2026-11-16T12:00:00Z", nil, "open", nil, "", "", "", "", 0, `[]`, "none"}
	_, err = s.writer.ExecContext(t.Context(), `INSERT INTO assist_cycles VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, row...)
	requireOK(t, err)
	run, err := s.Run(t.Context(), fixture.Run.ID)
	requireOK(t, err)
	if run.Assistance.Count != 4 {
		t.Fatal("root cycle lost after migration", run.Assistance)
	}
	row[1], row[7] = 5, 2
	if _, err = s.writer.ExecContext(t.Context(), `INSERT INTO assist_cycles VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, row...); err == nil {
		t.Fatal("open cycle index lost")
	}
	row[0] = "missing-migration-run"
	if _, err = s.writer.ExecContext(t.Context(), `INSERT INTO assist_cycles VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, row...); err == nil {
		t.Fatal("run foreign key lost")
	}
	if _, err = s.writer.ExecContext(t.Context(), `UPDATE assist_cycles SET cause='source_unavailable' WHERE run_id=? AND seq=1`, fixture.Run.ID); err == nil {
		t.Fatal("closed cycle immutability lost")
	}
}
