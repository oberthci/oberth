package store

import (
	"strconv"
	"testing"

	"github.com/oberthci/oberth/internal/stateport"
)

func TestMigratedAssistanceConstraints(t *testing.T) {
	for _, number := range []int{22, 23, 24} {
		t.Run(strconv.Itoa(number), func(t *testing.T) { checkMigratedAssistanceConstraints(t, number) })
	}
}

func checkMigratedAssistanceConstraints(t *testing.T, number int) {
	t.Helper()
	path, fixture := migrationFixturePath(t, number)
	s, err := Open(t.Context(), path, testOptions())
	requireOK(t, err)
	defer func() { requireOK(t, s.Close()) }()
	assertMigrationRecords(t, s, fixture)
	row := []any{fixture.Run.ID, 4, "", "root-fixer", "workflow-fixture", "added-root", "pod-root", 1, "2026-11-16T12:00:00Z", nil, "open", nil, "", "", "", "", 0, `[]`, "none", nil}
	_, err = s.writer.ExecContext(t.Context(), `INSERT INTO assist_cycles(`+assistCycleColumns+`) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, row...)
	requireOK(t, err)
	run, err := s.Run(t.Context(), fixture.Run.ID)
	requireOK(t, err)
	if run.Assistance.Count != 4 {
		t.Fatal("root cycle lost after migration", run.Assistance)
	}
	row[1], row[7] = 5, 2
	if _, err = s.writer.ExecContext(t.Context(), `INSERT INTO assist_cycles(`+assistCycleColumns+`) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, row...); err == nil {
		t.Fatal("open cycle index lost")
	}
	row[0] = "missing-migration-run"
	if _, err = s.writer.ExecContext(t.Context(), `INSERT INTO assist_cycles(`+assistCycleColumns+`) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, row...); err == nil {
		t.Fatal("run foreign key lost")
	}
	if _, err = s.writer.ExecContext(t.Context(), `UPDATE assist_cycles SET cause='source_unavailable' WHERE run_id=? AND seq=1`, fixture.Run.ID); err == nil {
		t.Fatal("closed cycle immutability lost")
	}
}

func TestSupportedSchemaOpenPreservesNativeTiming(t *testing.T) {
	for _, number := range []int{22, 23} {
		path, fixture := migrationFixturePath(t, number)
		db := pool(path, "rw", testOptions(), 1)
		const timing = `{"native_uid":"workflow-fixture","retained":"timing"}`
		_, err := db.ExecContext(t.Context(), `INSERT INTO native_timing(run_id,kind,path,value) VALUES(?,'workflow','',?)`, fixture.Run.ID, timing)
		requireOK(t, err)
		requireOK(t, db.Close())
		s, err := Open(t.Context(), path, testOptions())
		requireOK(t, err)
		var retained string
		requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT value FROM native_timing WHERE run_id=? AND kind='workflow' AND path=''`, fixture.Run.ID).Scan(&retained))
		if retained != timing {
			t.Fatal("supported schema open changed native timing", number)
		}
		requireOK(t, s.Close())
	}
}

func TestSupportedSchemaDoesNotInventReceiveEvidence(t *testing.T) {
	for _, number := range []int{22, 23} {
		path, fixture := migrationFixturePath(t, number)
		s, err := Open(t.Context(), path, testOptions())
		requireOK(t, err)
		run := fixture.Run
		heads, err := s.ReceivedHeads(t.Context(), stateport.ReceivedRef{Repo: run.Repo, Ref: run.Ref, ObjectSHA: run.ObjectSHA, RunID: run.ID})
		requireOK(t, err)
		if heads != nil {
			t.Fatal("run acquired unrecorded receive evidence", number, heads)
		}
		requireOK(t, s.Close())
	}
}
