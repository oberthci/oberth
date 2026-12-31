package store

import (
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/model"
)

func TestLiveFixBackfillDamagedReceipts(t *testing.T) {
	for name, damaged := range map[string]string{
		"broken JSON":   `{"Received":[`,
		"missing actor": `{"Received":[{"ref":"refs/heads/topic","object_sha":"bad"}]}`,
		"null actor":    `{"Actor":{"identity":null},"Received":[{"object_sha":"bad"}]}`,
		"empty actor":   `{"Actor":{"identity":""},"Received":[{"object_sha":"bad"}]}`,
		"wrong shape":   `{"Actor":{"identity":"nobody"},"Received":["broken",null,{"object_sha":false}]}`,
	} {
		t.Run(name, func(t *testing.T) {
			path, fixture := migrationFixturePath(t, 35)
			db := pool(path, "rw", testOptions(), 1)
			sha := strings.Repeat("c", 40)
			valid := receiveBinding{Repository: fixture.Repository.Canonical, Actor: actor.Actor{Identity: "kept"}, Received: []model.CIRequest{{Ref: "refs/heads/topic", ObjectSHA: sha}}}
			for id, raw := range map[string]string{"damaged": damaged, "normal": encode(valid)} {
				_, err := db.ExecContext(t.Context(), "INSERT INTO receives VALUES(?,?,?)", id, fixture.Repository.ID, []byte(raw))
				requireOK(t, err)
			}
			requireOK(t, db.Close())
			s, err := Open(t.Context(), path, testOptions())
			requireOK(t, err)
			t.Cleanup(func() { requireOK(t, s.Close()) })
			pushed, err := s.PushedCommit(t.Context(), valid.Repository, sha, "kept")
			if err != nil || !pushed {
				t.Fatal("valid parked receipt missing", err)
			}
			var rows int
			err = s.readers.QueryRowContext(t.Context(), "SELECT count(*) FROM commit_pushers WHERE actor IN ('','nobody')").Scan(&rows)
			if err != nil || rows != 0 {
				t.Fatal("malformed evidence in pusher table", rows, err)
			}
		})
	}
}

func TestLiveFixBackfillMissingRepository(t *testing.T) {
	path, fixture := migrationFixturePath(t, 35)
	db := pool(path, "rw", testOptions(), 1)
	repo, sha := fixture.Repository, strings.Repeat("c", 40)
	receipt := receiveBinding{Repository: repo.Canonical, Actor: actor.Actor{Identity: "worker"}, Received: []model.CIRequest{{Ref: "refs/heads/topic", ObjectSHA: sha}}}
	_, err := db.ExecContext(t.Context(), "PRAGMA foreign_keys=OFF")
	requireOK(t, err)
	for id, key := range map[string]int64{"orphan": -1, "kept": repo.ID} {
		_, err = db.ExecContext(t.Context(), "INSERT INTO receives VALUES(?,?,?)", id, key, []byte(encode(receipt)))
		requireOK(t, err)
	}
	_, err = db.ExecContext(t.Context(), "PRAGMA foreign_keys=ON")
	requireOK(t, err)
	requireOK(t, db.Close())
	s, err := Open(t.Context(), path, testOptions())
	requireOK(t, err)
	t.Cleanup(func() { requireOK(t, s.Close()) })
	var rows int
	err = s.readers.QueryRowContext(t.Context(), "SELECT count(*) FROM commit_pushers WHERE actor='worker' AND sha=?", sha).Scan(&rows)
	requireOK(t, err)
	pushed, err := s.PushedCommit(t.Context(), repo.Canonical, sha, "worker")
	if err != nil || !pushed || rows != 1 {
		t.Fatal("backfill must project only the valid receipt", pushed, rows, err)
	}
}

func TestLiveFixMigratedTagger(t *testing.T) {
	path, fixture := migrationFixturePath(t, 35)
	db := pool(path, "rw", testOptions(), 1)
	repo, sha := fixture.Repository.Canonical, strings.Repeat("c", 40)
	tag := model.CIRequest{ObjectSHA: strings.Repeat("b", 40), CommitSHA: &sha, Ref: "refs/tags/demo"}
	branch := model.CIRequest{ObjectSHA: sha, Ref: "refs/heads/topic"}
	for id, refs := range map[string][]model.CIRequest{"both": {tag, branch}, "tagger": {tag}} {
		b := receiveBinding{Repository: repo, Actor: actor.Actor{Identity: id}, Received: refs}
		_, err := db.ExecContext(t.Context(), "INSERT INTO receives VALUES(?,?,?)", id, fixture.Repository.ID, []byte(encode(b)))
		requireOK(t, err)
	}
	requireOK(t, db.Close())
	s, err := Open(t.Context(), path, testOptions())
	requireOK(t, err)
	t.Cleanup(func() { requireOK(t, s.Close()) })
	for _, name := range []string{"both", "tagger"} {
		all, err := s.PushedCommit(t.Context(), repo, sha, name)
		requireOK(t, err)
		disqualified, err := (commitActor{repo, sha, name}).pushed(t.Context(), s.readers, false)
		if err != nil || !all || disqualified != (name == "both") {
			t.Fatal("wrong pusher after migration", name, all, disqualified, err)
		}
	}
}
