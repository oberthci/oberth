package store

import "testing"

func TestMilestoneMigrationKeepsNullUnassigned(t *testing.T) {
	path, _ := migrationFixturePath(t, 27)
	source := pool(path, "rw", testOptions(), 1)
	_, err := source.ExecContext(t.Context(), `UPDATE issues SET value=json_set(value,'$.milestone',null) WHERE id=93`)
	requireOK(t, err)
	requireOK(t, source.Close())
	s, err := Open(t.Context(), path, testOptions())
	requireOK(t, err)
	t.Cleanup(func() { requireOK(t, s.Close()) })
	issue, err := s.Issue(t.Context(), 93)
	requireOK(t, err)
	if len(issue.Milestones) != 0 {
		t.Fatal("null membership stopped being unassigned", issue.Milestones)
	}
}
