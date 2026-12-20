package store

import "testing"

func TestLiveCommitSchema32PreservesPreviousCycles(t *testing.T) {
	path, fixture := migrationFixturePath(t, 31)
	s, err := Open(t.Context(), path, testOptions())
	requireOK(t, err)
	defer func() { requireOK(t, s.Close()) }()
	requireOK(t, checkSchema(t.Context(), s.readers, 32))
	assertMigrationRecords(t, s, fixture)
	var all, populated int
	requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT count(*),count(fix_sha) FROM assist_cycles`).Scan(&all, &populated))
	if all == 0 || populated != 0 {
		t.Fatal("migration invented commit-backed cycles", all, populated)
	}
}
