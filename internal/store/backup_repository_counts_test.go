package store

import (
	"reflect"
	"strings"
	"testing"
)

func assertEssentialTables(t *testing.T, source, restored *Store) {
	t.Helper()
	essentials := strings.Fields("protocol upstreams repositories issues issue_milestones issue_leases keys credentials pins install_admin invitations secret_grants capabilities authority_revision authority_grants schedule_pauses schedule_admissions pvc_owners")
	for _, name := range essentials {
		selection := "*"
		// The repository total follows retained runs, which essential archives omit.
		if name == "repositories" {
			selection = "id,upstream,name,canonical,archived,ssh_key_fingerprint"
		}
		before := backupSelectedRows(t, source.readers, name, selection)
		if len(before) == 0 {
			t.Fatalf("empty essential fixture table %s", name)
		}
		if got := backupSelectedRows(t, restored.readers, name, selection); !reflect.DeepEqual(got, before) {
			t.Errorf("essential table %s changed", name)
		}
	}
	var mismatches int
	requireOK(t, restored.readers.QueryRowContext(t.Context(), `SELECT count(*) FROM repositories WHERE run_count!=(SELECT count(*) FROM runs WHERE repo_id=repositories.id)`).Scan(&mismatches))
	if mismatches != 0 {
		t.Fatal("restored repository totals include omitted history", mismatches)
	}
	var seq int
	requireOK(t, restored.readers.QueryRowContext(t.Context(), `SELECT seq FROM sqlite_sequence WHERE name='issues'`).Scan(&seq))
	if seq != 200 {
		t.Fatal("issue identity counter changed", seq)
	}
}
