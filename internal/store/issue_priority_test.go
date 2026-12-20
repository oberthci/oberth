package store

import (
	"context"
	"database/sql"
	"errors"
	"testing"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport/contracttest"
)

func TestIssuePriorities(t *testing.T) { contracttest.IssuePriorities(t, testStore(t)) }

func TestIssuePriorityMigration(t *testing.T) {
	for _, rollback := range []bool{false, true} {
		t.Run(map[bool]string{false: "upgrade", true: "rollback"}[rollback], func(t *testing.T) {
			path, fixture := migrationFixturePath(t, 23)
			db := pool(path, "rw", testOptions(), 1)
			defer func() { requireOK(t, db.Close()) }()
			var before string
			requireOK(t, db.QueryRowContext(t.Context(), `SELECT group_concat(value) FROM (SELECT value FROM issues ORDER BY id)`).Scan(&before))
			target := currentSchema()
			if rollback {
				target = priorityMigrationFailureTarget()
			}
			err := migrate(t.Context(), db, testOptions().Protocol, target)
			if rollback {
				assertPriorityMigrationRollback(t, db, before, err)
				return
			}
			requireOK(t, err)
			var wrong int
			requireOK(t, db.QueryRowContext(t.Context(), `SELECT count(*) FROM issues WHERE priority!='medium' OR json_extract(value,'$.priority')!='medium'`).Scan(&wrong))
			if wrong != 0 {
				t.Fatal("migration did not default every issue")
			}
			s, err := Open(t.Context(), path, testOptions())
			requireOK(t, err)
			defer func() { requireOK(t, s.Close()) }()
			assertMigrationRecords(t, s, fixture)
			issues, err := s.Issues(t.Context(), nil, model.IssueFilter{Priority: "medium", Limit: 50})
			requireOK(t, err)
			if len(issues) != len(fixture.Issues) {
				t.Fatal("migrated priority filter lost rows")
			}
		})
	}
}

func TestIssuePriorityTotalsMatchScan(t *testing.T) {
	s := testStore(t)
	contracttest.IssuePriorities(t, s)
	for _, priority := range []string{"", "high", "medium", "low", "high,medium"} {
		requireTotalsMatchScan(t, s, repositoryIssueScope(nil), model.IssueFilter{Priority: priority, Limit: 10})
	}
}

func priorityMigrationFailureTarget() schemaDefinition {
	target := currentSchema()
	step := target.migrations[23]
	apply := step.apply
	step.apply = func(ctx context.Context, tx *sql.Tx) error {
		if err := apply(ctx, tx); err != nil {
			return err
		}
		return errors.New("injected priority migration failure")
	}
	target.migrations[23] = step
	return target
}

func assertPriorityMigrationRollback(t *testing.T, db *sql.DB, before string, err error) {
	t.Helper()
	if err == nil {
		t.Fatal("migration failure committed")
	}
	requireOK(t, checkLayout(t.Context(), db, baseline23))
	var after string
	var number int
	requireOK(t, db.QueryRowContext(t.Context(), `SELECT group_concat(value) FROM (SELECT value FROM issues ORDER BY id)`).Scan(&after))
	requireOK(t, db.QueryRowContext(t.Context(), `SELECT schema_number FROM protocol`).Scan(&number))
	if before != after || number != 23 {
		t.Fatal("rollback changed source")
	}
}

func TestIssueTabPriorities(t *testing.T) { contracttest.IssueTabPriorities(t, testStore(t)) }
