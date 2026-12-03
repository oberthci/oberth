package store

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"os"
	"testing"

	"github.com/oberthci/oberth/internal/publicerr"
)

func frozenSchema14() schemaDefinition {
	current := currentSchema()
	delete(current.migrations, 14)
	delete(current.migrations, 15)
	return schemaDefinition{number: 14, baseline: baseline14, migrations: current.migrations}
}

func TestSchema14To15RepositoryKeyPreservesHistory(t *testing.T) {
	path, fixture := migrationFixturePath(t, 14)
	s, err := open(t.Context(), path, testOptions(), frozenSchema14())
	requireOK(t, err)
	const timing = `{"native_uid":"workflow-fixture","retained":"timing"}`
	_, err = s.writer.ExecContext(t.Context(), `INSERT INTO native_timing(run_id,kind,path,value) VALUES(?,'workflow','',?)`, fixture.Run.ID, timing)
	requireOK(t, err)
	requireOK(t, s.Close())
	s, err = open(t.Context(), path, testOptions(), frozenSchema15())
	requireOK(t, err)
	defer func() { requireOK(t, s.Close()) }()
	assertMigrationRecords(t, s, fixture)
	fingerprint, err := s.RepositorySSHKey(t.Context(), fixture.Repository.ID)
	requireOK(t, err)
	if fingerprint != "" {
		t.Fatal("migration invented a repository key receipt")
	}
	var retained string
	requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT value FROM native_timing WHERE run_id=?`, fixture.Run.ID).Scan(&retained))
	if retained != timing {
		t.Fatal("key migration changed native timing")
	}
	requireOK(t, checkLayout(t.Context(), s.readers, baseline15))
}

func TestSchema15RefusesSchema14Reader(t *testing.T) {
	path, _ := migrationFixturePath(t, 14)
	s, err := open(t.Context(), path, testOptions(), frozenSchema15())
	requireOK(t, err)
	requireOK(t, s.Close())
	before, err := os.ReadFile(path)
	requireOK(t, err)
	_, err = open(t.Context(), path, testOptions(), frozenSchema14())
	requireCode(t, err, publicerr.SchemaRefused)
	after, err := os.ReadFile(path)
	requireOK(t, err)
	if !bytes.Equal(before, after) {
		t.Fatal("older reader changed schema 15 on refusal")
	}
}

func TestSchema15RepositoryKeyMigrationRollback(t *testing.T) {
	path, fixture := migrationFixturePath(t, 14)
	target := currentSchema()
	step := target.migrations[14]
	target.migrations[14] = schemaMigration{baseline: step.baseline, apply: func(ctx context.Context, tx *sql.Tx) error {
		if err := step.apply(ctx, tx); err != nil {
			return err
		}
		return errors.New("repository key migration interrupted")
	}}
	if _, err := open(t.Context(), path, testOptions(), target); err == nil {
		t.Fatal("interrupted key migration committed")
	}
	s, err := open(t.Context(), path, testOptions(), frozenSchema14())
	requireOK(t, err)
	defer func() { requireOK(t, s.Close()) }()
	assertMigrationRecords(t, s, fixture)
	requireOK(t, checkLayout(t.Context(), s.readers, baseline14))
}
