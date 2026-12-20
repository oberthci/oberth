package store

import (
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"testing"
	"time"
)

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
		}, 1},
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
			working, err := s.Issues(t.Context(), nil, model.IssueFilter{Limit: 50, View: "in-progress"})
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
	path, _ := migrationFixturePath(t, 22)
	db := pool(path, "rw", testOptions(), 1)
	lock.Agent, lock.Migrated = lock.Owner, true
	end := lock.ExpiresAt
	if end.Before(lock.AcquiredAt) {
		end = lock.AcquiredAt
	}
	lock.EndedAt = &end
	_, err := db.ExecContext(t.Context(), `INSERT INTO issue_leases(issue_id,value,released,observed) VALUES(90,?,1,1)`, encode(lock))
	requireOK(t, err)
	requireOK(t, db.Close())
	s, err := Open(t.Context(), path, testOptions())
	requireOK(t, err)
	t.Cleanup(func() { requireOK(t, s.Close()) })
	return s
}
