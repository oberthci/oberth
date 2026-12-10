package store

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"reflect"
	"testing"

	"github.com/oberthci/oberth/internal/stateport"
)

func TestIssueSessionMigrationPreserves19AndRollsBack(t *testing.T) {
	for _, rollback := range []bool{false, true} {
		t.Run(fmt.Sprint(rollback), func(t *testing.T) { checkIssueSessionMigration(t, rollback) })
	}
}

func checkIssueSessionMigration(t *testing.T, rollback bool) {
	path, fixture := migrationFixturePath(t, 19)
	target := currentSchema()
	if rollback {
		step := target.migrations[19]
		apply := step.apply
		step.apply = func(ctx context.Context, tx *sql.Tx) error {
			if err := apply(ctx, tx); err != nil {
				return err
			}
			return errors.New("injected migration failure")
		}
		target.migrations[19] = step
	}
	s, err := open(t.Context(), path, testOptions(), target)
	if rollback {
		if err == nil {
			_ = s.Close()
			t.Fatal("migration did not roll back")
		}
		old := schemaDefinition{number: 19, baseline: baseline19}
		s, err = open(t.Context(), path, testOptions(), old)
	}
	requireOK(t, err)
	defer func() { requireOK(t, s.Close()) }()
	assertMigrationRecords(t, s, fixture)
	if !rollback {
		records, err := s.LoadIssueSessions(t.Context())
		requireOK(t, err)
		if len(records) != 0 {
			t.Fatal(records)
		}
	}
}

func TestIssueSessionsPersistAndEssentialBackup(t *testing.T) {
	s := testStore(t)
	now := testOptions().Clock()
	ended := now
	want := map[string]stateport.IssueSessionRecord{"live": {Ref: "live-generation", Credential: "credential", Last: now}, "ended": {Ref: "ended-generation", Credential: "credential", Last: now, Ended: &ended}}
	for key, v := range want {
		requireOK(t, s.SaveIssueSession(t.Context(), key, v, nil))
	}
	got, err := s.LoadIssueSessions(t.Context())
	requireOK(t, err)
	if !reflect.DeepEqual(got, want) {
		t.Fatal("persistence changed generations", got)
	}
	backup, err := NewBackup(s.path)
	requireOK(t, err)
	options := stateport.Options{Schema: Schema, Protocol: testOptions().Protocol}
	var archive bytes.Buffer
	_, err = backup.Snapshot(t.Context(), options, &archive)
	requireOK(t, err)
	path := s.path + ".sessions"
	_, err = backup.Restore(t.Context(), stateport.RestoreRequest{Options: options, Destination: path}, bytes.NewReader(archive.Bytes()))
	requireOK(t, err)
	restored, err := Open(t.Context(), path, testOptions())
	requireOK(t, err)
	defer func() { requireOK(t, restored.Close()) }()
	got, err = restored.LoadIssueSessions(t.Context())
	requireOK(t, err)
	if !reflect.DeepEqual(got, want) {
		t.Fatal("essential backup lost generations", got)
	}
}

func TestIssueSessionsBoundedReplacementIsAtomic(t *testing.T) {
	s := testStore(t)
	record := stateport.IssueSessionRecord{Ref: "generation", Credential: "credential", Last: testOptions().Clock()}
	_, err := s.writer.ExecContext(t.Context(), `WITH RECURSIVE n(x) AS (SELECT 1 UNION ALL SELECT x+1 FROM n WHERE x<?) INSERT INTO issue_sessions SELECT cast(x AS TEXT),? FROM n`, stateport.IssueSessionLimit, encode(record))
	requireOK(t, err)
	if err := s.SaveIssueSession(t.Context(), "new", record, nil); err == nil {
		t.Fatal("session bound exceeded")
	}
	got, err := s.LoadIssueSessions(t.Context())
	requireOK(t, err)
	if len(got) != stateport.IssueSessionLimit {
		t.Fatal("refusal changed retained generations", len(got))
	}
	requireOK(t, s.SaveIssueSession(t.Context(), "new", record, []string{"1"}))
	got, err = s.LoadIssueSessions(t.Context())
	requireOK(t, err)
	if len(got) != stateport.IssueSessionLimit || got["new"].Ref != "generation" || got["1"].Ref != "" {
		t.Fatal("reclamation was not atomic", len(got))
	}
}

func TestIssueSessionsDoNotPublishIssueChanges(t *testing.T) {
	s := testStore(t)
	watch := s.Subscribe(stateport.ChangeScope{All: true})
	defer watch.Close()
	before, err := s.Events(t.Context(), stateport.EventFilter{Limit: 10})
	requireOK(t, err)
	var auditBefore, auditAfter int
	requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT count(*) FROM audit`).Scan(&auditBefore))
	record := stateport.IssueSessionRecord{Ref: "generation", Credential: "credential", Last: testOptions().Clock()}
	requireOK(t, s.SaveIssueSession(t.Context(), "bridge", record, nil))
	assertHint(t, watch, false)
	after, err := s.Events(t.Context(), stateport.EventFilter{Limit: 10})
	requireOK(t, err)
	requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT count(*) FROM audit`).Scan(&auditAfter))
	if after.LatestID != before.LatestID || auditAfter != auditBefore {
		t.Fatal("session activity manufactured issue history", before, after, auditBefore, auditAfter)
	}
}
