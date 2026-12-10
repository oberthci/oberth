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
		checkMigratedLegacyLease(t, db, lock)
	}
}

func checkMigratedLegacyLease(t *testing.T, db *sql.DB, lock model.IssueLock) {
	t.Helper()
	var raw string
	var released bool
	requireOK(t, db.QueryRowContext(t.Context(), `SELECT value,released FROM issue_leases WHERE issue_id=90`).Scan(&raw, &released))
	var migrated model.IssueLock
	requireOK(t, json.Unmarshal([]byte(raw), &migrated))
	if migrated.Agent != "legacy" || migrated.ExpiresAt != lock.ExpiresAt {
		t.Fatal("side-table mapping or expiry changed", migrated)
	}
	if !migrated.Migrated || !released || migrated.EndedAt == nil || !migrated.EndedAt.Equal(lock.ExpiresAt) {
		t.Fatal("legacy lock was not migrated as history ended at its expiry", released, migrated.EndedAt)
	}
}

// A schema-18 lock never comes back as a live lease: not through a claim by the
// same identity and host, not through a branch run that maps it, and not when it
// was still inside its five minutes at the upgrade.
func TestIssueLeaseMigrationNeverRevivesLegacyLocks(t *testing.T) {
	now := testOptions().Clock()
	expired := model.IssueLock{Owner: "worker", Host: "node", AcquiredAt: now.Add(-240 * time.Hour), ExpiresAt: now.Add(-240*time.Hour + 5*time.Minute)}
	unexpired := model.IssueLock{Owner: "worker", Host: "node", AcquiredAt: now, ExpiresAt: now.Add(5 * time.Minute)}
	claim := stateport.IssueLockRequest{ID: 50, Owner: "worker", Display: model.IssueLockDisplay{Host: "node"}}
	run := `UPDATE runs SET ref='refs/heads/fix/90-work',status='running',origin=json_set(origin,'$.actor','worker','$.trigger','branch') WHERE id='migration-run'`
	for _, test := range []struct {
		name    string
		legacy  model.IssueLock
		act     func(*testing.T, *Store)
		working int
	}{
		{"expired, then claim", expired, func(t *testing.T, s *Store) {
			requireOK(t, s.ChangeIssueLock(t.Context(), stateport.Action{Actor: "worker"}, claim))
		}, 1},
		{"expired, then run", expired, func(t *testing.T, s *Store) {
			_, err := s.writer.ExecContext(t.Context(), run)
			requireOK(t, err)
		}, 0},
		{"unexpired at upgrade", unexpired, func(*testing.T, *Store) {}, 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			s := legacyLockStore(t, test.legacy)
			test.act(t, s)
			v, err := s.Issue(t.Context(), 90)
			requireOK(t, err)
			if v.Lock != nil || v.LastWorker == nil || v.LastWorker.Owner != "worker" || v.LastWorker.Live(now) {
				t.Fatal("legacy lock is live after the upgrade", v.Lock, v.LastWorker)
			}
			working, err := s.Issues(t.Context(), nil, model.IssueFilter{Limit: 50, Working: true})
			requireOK(t, err)
			if len(working) != test.working {
				t.Fatal("legacy lock counted as current work", len(working), test.working)
			}
		})
	}
}

func TestIssueLeaseMigratedHolderClaimsFresh(t *testing.T) {
	now := testOptions().Clock()
	s := legacyLockStore(t, model.IssueLock{Owner: "worker", Host: "node", AcquiredAt: now.Add(-time.Minute), ExpiresAt: now.Add(4 * time.Minute)})
	v, err := s.Issue(t.Context(), 90)
	requireOK(t, err)
	if v.Lock != nil || v.LastWorker == nil || v.LastWorker.Live(now) {
		t.Fatal("lock inside its five minutes at the upgrade is live", v.Lock, v.LastWorker)
	}
	requireOK(t, s.ChangeIssueLock(t.Context(), stateport.Action{Actor: "worker"}, stateport.IssueLockRequest{ID: 90, Owner: "worker", Display: model.IssueLockDisplay{Host: "node"}}))
	v, err = s.Issue(t.Context(), 90)
	requireOK(t, err)
	if v.Lock == nil || v.LastWorker != nil || !v.Lock.AcquiredAt.Equal(now) || !v.Lock.ExpiresAt.Equal(now.Add(model.IssueLeaseDuration)) || !v.Lock.Live(now) {
		t.Fatal("same identity did not get a fresh lease", v.Lock, v.LastWorker)
	}
}

func legacyLockStore(t *testing.T, lock model.IssueLock) *Store {
	t.Helper()
	path, _ := migrationFixturePath(t, 18)
	db := pool(path, "rw", testOptions(), 1)
	_, err := db.ExecContext(t.Context(), `UPDATE issues SET value=json_set(value,'$.lock',json(?)) WHERE id=90`, encode(lock))
	requireOK(t, err)
	requireOK(t, migrate(t.Context(), db, testOptions().Protocol, currentSchema()))
	requireOK(t, db.Close())
	s, err := Open(t.Context(), path, testOptions())
	requireOK(t, err)
	t.Cleanup(func() { requireOK(t, s.Close()) })
	return s
}
