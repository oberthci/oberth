package store

import "testing"

func TestTimingSchema9MigrationLeavesOldTimingUnknown(t *testing.T) {
	t.Parallel()
	path, fixture := migrationFixturePath(t, 8)
	s, err := Open(t.Context(), path, testOptions())
	requireOK(t, err)
	defer func() { requireOK(t, s.Close()) }()
	assertMigrationRecords(t, s, fixture)
	var count int
	requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT count(*) FROM native_timing`).Scan(&count))
	if count != 0 {
		t.Fatal("migration guessed old native timing", count)
	}
}
