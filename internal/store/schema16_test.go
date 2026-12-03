package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
)

func frozenSchema15() schemaDefinition {
	current := currentSchema()
	delete(current.migrations, 15)
	current.number, current.baseline = 15, baseline15
	return current
}

func TestSchema15To16IndexesRecordedFailures(t *testing.T) {
	path, fixture := migrationFixturePath(t, 15)
	s, err := Open(t.Context(), path, testOptions())
	requireOK(t, err)
	assertMigrationRecords(t, s, fixture)
	fingerprint, err := s.RepositorySSHKey(t.Context(), fixture.Repository.ID)
	requireOK(t, err)
	if fingerprint != "SHA256:fixture-repository" {
		t.Fatal("index migration changed the repository key receipt", fingerprint)
	}
	q := stateport.HoldAction{RunID: fixture.Run.ID, NodeID: "node-build", PodUID: "pod-build",
		Cycle: &stateport.AssistCycleChange{Generation: 1, NativeUID: "workflow-fixture"}}
	_, banner, err := s.AssistBanner(t.Context(), q)
	requireOK(t, err)
	if !strings.Contains(banner, "\n- failed: exit 1\n") {
		t.Fatal("index migration lost the historical failure", banner)
	}
	_, err = s.writer.ExecContext(t.Context(), `DROP INDEX assist_audit_failure`)
	requireOK(t, err)
	requireOK(t, s.Close())
	_, err = Open(t.Context(), path, testOptions())
	requireCode(t, err, publicerr.SchemaRefused)
}

func TestSchema16IndexMigrationRollback(t *testing.T) {
	path, fixture := migrationFixturePath(t, 15)
	target := currentSchema()
	step := target.migrations[15]
	target.migrations[15] = schemaMigration{baseline: step.baseline, apply: func(ctx context.Context, tx *sql.Tx) error {
		if err := step.apply(ctx, tx); err != nil {
			return err
		}
		return errors.New("index migration interrupted")
	}}
	if _, err := open(t.Context(), path, testOptions(), target); err == nil {
		t.Fatal("interrupted index migration committed")
	}
	s, err := open(t.Context(), path, testOptions(), frozenSchema15())
	requireOK(t, err)
	defer func() { requireOK(t, s.Close()) }()
	assertMigrationRecords(t, s, fixture)
	fingerprint, err := s.RepositorySSHKey(t.Context(), fixture.Repository.ID)
	requireOK(t, err)
	if fingerprint != "SHA256:fixture-repository" {
		t.Fatal("index migration changed the repository key receipt", fingerprint)
	}
	requireOK(t, checkLayout(t.Context(), s.readers, baseline15))
}
