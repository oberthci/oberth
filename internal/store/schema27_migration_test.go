package store

import (
	"context"
	"database/sql"
	"errors"
	"reflect"
	"testing"

	"github.com/oberthci/oberth/internal/stateport"
)

// The 26-to-27 step adds certificate records without changing existing rows. Only the
// current installation administrator gets one, the record install writes; enrolled and
// revoked lanes have none and renew after an administrator's uplink_cert.
func TestCertificateRecordsSchema27Upgrade(t *testing.T) {
	path, fixture := migrationFixturePath(t, 26)
	source := pool(path, "ro", testOptions(), 1)
	before := schema27PreservedRows(t, source)
	var keys int
	requireOK(t, source.QueryRowContext(t.Context(), `SELECT count(*) FROM keys k JOIN pins p ON p.fingerprint=k.fingerprint`).Scan(&keys))
	requireOK(t, source.Close())
	if keys != 3 {
		t.Fatal("schema 26 fixture lacks certificate identities", keys)
	}
	s, err := Open(t.Context(), path, testOptions())
	requireOK(t, err)
	t.Cleanup(func() { requireOK(t, s.Close()) })
	requireOK(t, checkSchema(t.Context(), s.readers, Schema))
	requireOK(t, checkLayout(t.Context(), s.readers, baseline))
	assertMigrationRecords(t, s, fixture)
	requireRecord(t, s, "SHA256:fixture-install-admin", stateport.CertificateRecord{TTL: stateport.InstallAdminTTL})
	for _, fingerprint := range []string{"SHA256:fixture-lane", "SHA256:fixture-revoked-lane"} {
		if _, found, err := s.CertificateRecord(t.Context(), fingerprint); err != nil || found {
			t.Fatal("migration invented a certificate record", fingerprint, err)
		}
	}
	if !reflect.DeepEqual(before, schema27PreservedRows(t, s.readers)) {
		t.Fatal("schema 27 upgrade changed existing rows")
	}
}

func schema27PreservedRows(t *testing.T, db *sql.DB) map[string][]string {
	t.Helper()
	tx, err := db.BeginTx(t.Context(), nil)
	requireOK(t, err)
	names, err := backupTableNames(t.Context(), tx)
	requireOK(t, err)
	requireOK(t, tx.Rollback())
	rows := make(map[string][]string)
	for _, name := range names {
		if name != "protocol" && name != "certificate_records" && name != "issue_milestones" && name != "observation_owners" {
			rows[name] = backupRows(t, db, name)
		}
	}
	return rows
}

func TestCertificateRecordsSchema27Rollback(t *testing.T) {
	path, fixture := migrationFixturePath(t, 26)
	target := currentSchema()
	step := target.migrations[26]
	target.migrations[26] = schemaMigration{baseline: step.baseline, apply: func(ctx context.Context, tx *sql.Tx) error {
		if err := step.apply(ctx, tx); err != nil {
			return err
		}
		return errors.New("injected certificate record migration failure")
	}}
	if s, err := open(t.Context(), path, testOptions(), target); err == nil {
		requireOK(t, s.Close())
		t.Fatal("failed certificate record migration committed")
	}
	s, err := open(t.Context(), path, testOptions(), schemaDefinition{number: 26, baseline: baseline26})
	requireOK(t, err)
	defer func() { requireOK(t, s.Close()) }()
	assertMigrationRecords(t, s, fixture)
	var tables int
	requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT count(*) FROM sqlite_master WHERE name='certificate_records'`).Scan(&tables))
	if tables != 0 {
		t.Fatal("rolled back migration retained certificate records")
	}
}
