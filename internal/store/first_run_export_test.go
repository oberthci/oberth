package store

import (
	"database/sql"
	"database/sql/driver"
	"fmt"
	"sync/atomic"
	"testing"

	"github.com/oberthci/oberth/internal/sourcecontract"
	"github.com/oberthci/oberth/internal/stateport"
	"modernc.org/sqlite"
)

//nolint:gochecknoglobals // The serial test meters accesses to its own payload view.
var firstRunExportBytes atomic.Int64

//nolint:gochecknoinits // SQLite functions are registered before pools open.
func init() {
	sqlite.MustRegisterScalarFunction("oberth_test_first_export", 1, func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
		if body, ok := args[0].([]byte); ok {
			firstRunExportBytes.Add(int64(len(body)))
		}
		return args[0], nil
	})
}

func TestFirstRunListDistinctExports(t *testing.T) {
	s, repos := sizedListCostFixture(t, 240)
	setDistinctRunExports(t, s, 100, 2400)
	s = reopenRunExportFixture(t, s)

	// Instrument the legacy value column without changing the saved evidence.
	_, err := s.writer.ExecContext(t.Context(), `
ALTER TABLE payloads RENAME TO measured_payloads;
CREATE VIEW payloads AS SELECT digest, oberth_test_first_export(value) AS value FROM measured_payloads;`)
	requireOK(t, err)
	firstRunExportBytes.Store(0)
	rows, err := s.Runs(t.Context(), stateport.RunFilter{Limit: 100, Repositories: repos})
	requireOK(t, err)
	checkDistinctExportRows(t, rows, 100)
	if bytes := firstRunExportBytes.Load(); bytes != 0 {
		t.Fatalf("first run page read %d export payload bytes", bytes)
	}
}

func reopenRunExportFixture(t *testing.T, seed *Store) *Store {
	t.Helper()
	path, options := seed.path, seed.options
	requireOK(t, seed.Close())
	s, err := Open(t.Context(), path, options)
	requireOK(t, err)
	t.Cleanup(func() { requireOK(t, s.Close()) })
	return s
}

func checkDistinctExportRows(t *testing.T, rows []stateport.Run, limit int) {
	t.Helper()
	if len(rows) != limit {
		t.Fatalf("first page has %d rows, want %d", len(rows), limit)
	}
	for i, row := range rows {
		want := fmt.Sprintf("refs/heads/saved-%03d", 100-i)
		if row.DefaultBranchRef != want {
			t.Fatalf("row %d default ref is %q, want %q", i, row.DefaultBranchRef, want)
		}
	}
}

// Use independent checkout commits with the same tag set and 41 matching
// bindings per run. The acceptance codec writes every content-addressed export.
func setDistinctRunExports(t *testing.T, s *Store, count, tags int) {
	t.Helper()
	const sha = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	export := sourcecontract.Export{Tags: make([]sourcecontract.Ref, tags)}
	for i := range export.Tags {
		export.Tags[i] = sourcecontract.Ref{Name: fmt.Sprintf("refs/tags/release-%04d", i), ObjectSHA: sha, CommitSHA: sha}
	}

	tx, err := s.writer.BeginTx(t.Context(), nil)
	requireOK(t, err)
	defer func() { _ = tx.Rollback() }()
	for i := 1; i <= count; i++ {
		putDistinctRunExport(t, tx, export, count, i)
	}
	requireOK(t, tx.Commit())
}

func putDistinctRunExport(t *testing.T, tx *sql.Tx, export sourcecontract.Export, count, i int) {
	t.Helper()
	commit := fmt.Sprintf("%040x", i)
	export.Ref = sourcecontract.Ref{Name: "refs/heads/topic", ObjectSHA: commit, CommitSHA: commit}
	export.DefaultBranch = sourcecontract.Ref{Name: fmt.Sprintf("refs/heads/saved-%03d", i), ObjectSHA: commit, CommitSHA: commit}
	binding := []byte(encode(map[string]any{"source_bindings": []map[string]any{{"export": export}}}))
	stored, err := storePayloadJSON(t.Context(), tx, binding, "admission")
	requireOK(t, err)
	_, err = tx.ExecContext(t.Context(), `UPDATE runs SET admission=CAST(json_set(admission,'$.source_bindings',json(
 (SELECT json_group_array(json_set(binding.value,'$.export',json_extract(?,'$.source_bindings[0].export'),'$.revision.commit',?))
  FROM json_each(runs.admission,'$.source_bindings') AS binding) )) AS BLOB), summary=json_set(summary,'$.commit_sha',?,'$.object_sha',?)
 WHERE sequence=(SELECT max(sequence) FROM runs)-?`, string(stored), commit, commit, commit, count-i)
	requireOK(t, err)
}

func TestMigratedRunListRefs(t *testing.T) {
	path, fixture := migrationFixturePath(t, 29)
	s, err := Open(t.Context(), path, testOptions())
	requireOK(t, err)
	t.Cleanup(func() { requireOK(t, s.Close()) })
	want := fixture.Run.Admission.SourceBindings[0].Export.DefaultBranch.Name
	if want == "" {
		t.Fatal("the previous writer fixture must save a default ref")
	}
	rows, err := s.Runs(t.Context(), stateport.RunFilter{Limit: 10})
	requireOK(t, err)
	for _, row := range rows {
		if row.ID == fixture.Run.ID && row.DefaultBranchRef == want {
			return
		}
	}
	t.Fatalf("migrated history lacks default ref %q for %q", want, fixture.Run.ID)
}
