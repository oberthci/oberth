package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"testing"
	"time"
)

func TestIssueLeaseMigrationPreservesLegacyExpiryAndRollback(t *testing.T) {
	for _, rollback := range []bool{false, true} {
		t.Run(map[bool]string{false: "upgrade", true: "rollback"}[rollback], func(t *testing.T) {
			checkIssueLeaseMigration(t, rollback)
		})
	}
}

func checkIssueLeaseMigration(t *testing.T, rollback bool) {
	path, _ := migrationFixturePath(t, 18)
	db := pool(path, "rw", testOptions(), 1)
	defer func() { requireOK(t, db.Close()) }()
	now := testOptions().Clock()
	lock := model.IssueLock{Owner: "legacy", Host: "node", AcquiredAt: now, ExpiresAt: now.Add(5 * time.Minute)}
	_, err := db.ExecContext(t.Context(), `UPDATE issues SET value=json_set(value,'$.lock',json(?)) WHERE id=90`, encode(lock))
	requireOK(t, err)
	target := currentSchema()
	if rollback {
		step := target.migrations[18]
		apply := step.apply
		step.apply = func(ctx context.Context, tx *sql.Tx) error {
			if err := apply(ctx, tx); err != nil {
				return err
			}
			return errors.New("injected migration failure")
		}
		target.migrations[18] = step
	}
	err = migrate(t.Context(), db, testOptions().Protocol, target)
	if rollback {
		if err == nil {
			t.Fatal("migration unexpectedly succeeded")
		}
		requireOK(t, checkProtocol(t.Context(), db, stateport.Options{Schema: 18, Protocol: testOptions().Protocol}))
		requireOK(t, checkLayout(t.Context(), db, baseline18))
	} else {
		requireOK(t, err)
	}
	var raw string
	requireOK(t, db.QueryRowContext(t.Context(), `SELECT value FROM issues WHERE id=90`).Scan(&raw))
	var v model.Issue
	requireOK(t, json.Unmarshal([]byte(raw), &v))
	if v.Lock.ExpiresAt != lock.ExpiresAt || v.Lock.Owner != "legacy" || v.Revision != 1 {
		t.Fatal("migration renewed or edited legacy lock", v)
	}
	if v.Lock.Agent != "" {
		t.Fatal("migration changed authored JSON", v.Lock)
	}
	if !rollback {
		requireOK(t, db.QueryRowContext(t.Context(), `SELECT value FROM issue_leases WHERE issue_id=90`).Scan(&raw))
		var migrated model.IssueLock
		requireOK(t, json.Unmarshal([]byte(raw), &migrated))
		if migrated.Agent != "legacy" || migrated.ExpiresAt != lock.ExpiresAt {
			t.Fatal("side-table mapping or expiry changed", migrated)
		}
	}
}
