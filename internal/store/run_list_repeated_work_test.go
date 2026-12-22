package store

import (
	"database/sql"
	"testing"

	"github.com/oberthci/oberth/internal/stateport"
	sqlite3 "modernc.org/sqlite/lib"
)

func TestNonPassedPlansSkipQualificationWork(t *testing.T) {
	s, _ := sizedListCostFixture(t, 100)
	_, err := s.writer.ExecContext(t.Context(), `UPDATE runs SET status='failed',summary=json_set(summary,'$.status','failed'),admission=json_set(admission,'$.plan.entries',json((SELECT json_group_array(json_remove(value,'$.credential_reason')) FROM json_each(runs.admission,'$.plan.entries'))),'$.plan.entries[0].name',id)`)
	requireOK(t, err)
	page, args := runListSelection(stateport.RunFilter{Status: "failed", Limit: 100}, 0)
	rows, _, steps := holdSQLWork(t, s, runHistoryInputQuery(page), args)
	t.Logf("unique failed plans: rows=%d steps=%d", rows, steps)
	if rows != 100 || steps > 120000 {
		t.Fatalf("unused pass qualification: rows=%d steps=%d", rows, steps)
	}
}

func TestRunListCandidatesLoadPatchActorsOnce(t *testing.T) {
	s := testStore(t)
	var root, column int
	requireOK(t, s.readers.QueryRowContext(t.Context(), "SELECT rootpage FROM sqlite_schema WHERE name='runs'").Scan(&root))
	requireOK(t, s.readers.QueryRowContext(t.Context(), "SELECT cid FROM pragma_table_info('runs') WHERE name='patch_actors'").Scan(&column))
	q, args := runListCandidateQuery(stateport.RunFilter{Status: "running", HoldCandidatesOnly: true})
	rows, err := s.readers.QueryContext(t.Context(), "EXPLAIN "+q, args...)
	requireOK(t, err)
	cursors := map[int]bool{}
	loads := 0
	for rows.Next() {
		var addr, p1, p2, p3, p5 int
		var opcode string
		var p4, comment sql.NullString
		requireOK(t, rows.Scan(&addr, &opcode, &p1, &p2, &p3, &p4, &p5, &comment))
		if opcode == "OpenRead" {
			cursors[p1] = p2 == root && p3 == 0
		}
		if opcode == "Column" && cursors[p1] && p2 == column && p5&(sqlite3.OPFLAG_LENGTHARG|sqlite3.OPFLAG_TYPEOFARG) == 0 {
			loads++
		}
	}
	requireOK(t, rows.Err())
	requireOK(t, rows.Close())
	if loads != 1 {
		t.Fatalf("patch actor payload loads=%d; want one", loads)
	}
}

func TestRunListPatchedFactsMatchSQL(t *testing.T) {
	s, _ := sizedListCostFixture(t, 1)
	f := stateport.RunFilter{Status: "passed"}
	for _, actors := range []string{`[]`, `["operator"]`, `["operator","operator"]`} {
		_, err := s.writer.ExecContext(t.Context(), "UPDATE runs SET patch_actors=?", actors)
		requireOK(t, err)
		tx, err := s.readers.BeginTx(t.Context(), nil)
		requireOK(t, err)
		got, _, err := readRunListCandidates(t.Context(), tx, f)
		requireOK(t, err)
		var want bool
		requireOK(t, tx.QueryRowContext(t.Context(), "SELECT json_array_length(patch_actors)>0 FROM runs").Scan(&want))
		requireOK(t, tx.Rollback())
		if len(got) != 1 || got[0].Patched != want {
			t.Fatalf("patch facts differ for %s: %+v", actors, got)
		}
	}
}
