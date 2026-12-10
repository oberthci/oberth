package store

import (
	"context"
	"database/sql"
	"errors"
	"testing"
)

func TestReceivedIndexMigrationReplaysLivenessAndRollsBack(t *testing.T) {
	for _, rollback := range []bool{false, true} {
		t.Run(map[bool]string{false: "upgrade", true: "rollback"}[rollback], func(t *testing.T) {
			checkReceivedIndexMigration(t, rollback)
		})
	}
}

func checkReceivedIndexMigration(t *testing.T, rollback bool) {
	path, _ := migrationFixturePath(t, 20)
	db := pool(path, "rw", testOptions(), 1)
	defer func() { requireOK(t, db.Close()) }()
	var repoID int64
	requireOK(t, db.QueryRowContext(t.Context(), `SELECT id FROM repositories LIMIT 1`).Scan(&repoID))
	bodies := []string{
		`{"Received":[{"ref":"refs/heads/gone","object_sha":"aaaa","previous_sha":"bbbb"},{"ref":"refs/tags/v1","object_sha":"aaaa","previous_sha":"bbbb"}]}`,
		`{"Deletions":[{"Request":{"ref":"refs/heads/gone"}},{"Request":{"ref":"refs/tags/v1"}}]}`,
		`{"Received":[{"ref":"refs/tags/v1","object_sha":"cccc","previous_sha":"aaaa"}]}`,
	}
	for i, body := range bodies {
		_, err := db.ExecContext(t.Context(), `INSERT INTO receives VALUES(?,?,?)`, string(rune('a'+i)), repoID, body)
		requireOK(t, err)
	}
	target := currentSchema()
	if rollback {
		step := target.migrations[20]
		apply := step.apply
		step.apply = func(ctx context.Context, tx *sql.Tx) error {
			if err := apply(ctx, tx); err != nil {
				return err
			}
			return errors.New("injected migration failure")
		}
		target.migrations[20] = step
	}
	err := migrate(t.Context(), db, testOptions().Protocol, target)
	if rollback {
		if err == nil {
			t.Fatal("migration unexpectedly succeeded")
		}
		requireOK(t, checkLayout(t.Context(), db, baseline20))
		return
	}
	requireOK(t, err)
	checkMigratedReceivedIndex(t, db, repoID)
}

func checkMigratedReceivedIndex(t *testing.T, db *sql.DB, repoID int64) {
	for ref, want := range map[string]bool{"refs/heads/gone": true, "refs/tags/v1": false} {
		var deleted bool
		requireOK(t, db.QueryRowContext(t.Context(), `SELECT deleted FROM receive_heads WHERE repo_id=? AND ref=?`, repoID, ref).Scan(&deleted))
		if deleted != want {
			t.Fatal(ref, deleted)
		}
	}
	var object, heads string
	requireOK(t, db.QueryRowContext(t.Context(), `SELECT object_sha,heads FROM receive_heads WHERE repo_id=? AND ref='refs/tags/v1'`, repoID).Scan(&object, &heads))
	if object != "cccc" || heads != `["aaaa"]` {
		t.Fatal("migration changed receive evidence", object, heads)
	}
}
