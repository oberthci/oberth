package store

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
)

func frozenSchema6() schemaDefinition {
	return schemaDefinition{number: 6, baseline: baseline6, migrations: map[int]schemaMigration{}}
}

func frozenSchema7() schemaDefinition {
	return schemaDefinition{number: 7, baseline: baseline7, migrations: map[int]schemaMigration{6: currentSchema().migrations[6]}}
}

func TestArchiveSchema8RetainsPreviousCodeEvidence(t *testing.T) {
	for _, source := range []int{6, 7} {
		t.Run(strconv.Itoa(source), func(t *testing.T) {
			path, fixture := migrationFixturePath(t, source)
			s, err := open(t.Context(), path, testOptions(), frozenSchema8())
			if err != nil {
				t.Fatal("archive migration cannot open the previous schema", source, err)
			}
			assertMigrationRecords(t, s, fixture)
			version, _, err := s.StateMetadata(t.Context())
			requireOK(t, err)
			if version != 8 {
				t.Fatal("archive columns did not receive schema 8", version)
			}
			assertArchiveMigrationDefaults(t, s, fixture)
			assertMigratedReceiveReplay(t, s, fixture)
			requireOK(t, s.Close())
			assertSchema7RefusesArchiveDatabase(t, path)
			assertArchiveCurrentOpenIsReadOnly(t, path, fixture)
		})
	}
}

func assertArchiveMigrationDefaults(t *testing.T, s *Store, fixture migrationFixture) {
	t.Helper()
	state, err := s.ArchiveState(t.Context(), fixture.Run.ID)
	requireOK(t, err)
	receipt, completed := "", false
	if fixture.Purge != nil {
		receipt, completed = fixture.Purge.ID, fixture.Purge.Completed
	}
	if state.Generation != 0 || state.Handoff != nil || state.Snapshot != nil || state.Receipt != receipt || state.Completed != completed || !state.BegunAt.IsZero() || !state.CompletedAt.IsZero() {
		t.Fatal("migration invented archive ownership or changed a legacy receipt", state)
	}
}

func assertMigratedReceiveReplay(t *testing.T, s *Store, fixture migrationFixture) {
	t.Helper()
	if fixture.ReceiveID == "" {
		return
	}
	// Replay is a current-reader contract. Keep the frozen schema-8 database
	// untouched for its layout/refusal checks, and upgrade a faithful private copy.
	path := filepath.Join(t.TempDir(), "replay.sqlite")
	_, err := s.writer.ExecContext(t.Context(), `VACUUM INTO ?`, path)
	requireOK(t, err)
	s, err = Open(t.Context(), path, testOptions())
	requireOK(t, err)
	defer func() { requireOK(t, s.Close()) }()
	var binding receiveBinding
	requireOK(t, json.Unmarshal(fixture.ReceiveBinding, &binding))
	request := binding.Runs[0].Request
	prepared, err := admissioncontract.Seal(fixture.Run.Admission)
	requireOK(t, err)
	before := independentHead(t, s.readers)
	replay, err := s.AcceptBatch(t.Context(), stateport.BatchAcceptance{ReceiveID: fixture.ReceiveID, Repository: request.Repo, Actor: request.Actor, Runs: []stateport.Acceptance{{Request: request, Prepared: prepared}}})
	requireOK(t, err)
	if replay.Fresh || len(replay.Runs) != 1 || replay.Runs[0].ID != fixture.Run.ID || independentHead(t, s.readers) != before {
		t.Fatal("archive migration lost the receive receipt or replay identity", replay)
	}
}

func assertSchema7RefusesArchiveDatabase(t *testing.T, path string) {
	t.Helper()
	before, err := os.ReadFile(path)
	requireOK(t, err)
	_, err = open(t.Context(), path, testOptions(), frozenSchema7())
	requireCode(t, err, publicerr.SchemaRefused)
	if publicerr.Classify(err).Reason() != "Database schema is newer." {
		t.Fatal("schema-7 reader did not recognize the archive schema boundary", err)
	}
	after, err := os.ReadFile(path)
	requireOK(t, err)
	if !bytes.Equal(before, after) {
		t.Fatal("older reader changed the migrated database")
	}
}

func assertArchiveCurrentOpenIsReadOnly(t *testing.T, path string, fixture migrationFixture) {
	t.Helper()
	before, err := os.ReadFile(path)
	requireOK(t, err)
	s, err := open(t.Context(), path, testOptions(), frozenSchema8())
	requireOK(t, err)
	assertMigrationRecords(t, s, fixture)
	requireOK(t, s.Close())
	after, err := os.ReadFile(path)
	requireOK(t, err)
	if !bytes.Equal(before, after) {
		t.Fatal("current-schema open rewrote retained evidence")
	}
}

func TestArchiveSchema8FailureRollsBackEveryStep(t *testing.T) {
	for _, source := range []int{6, 7} {
		t.Run(strconv.Itoa(source), func(t *testing.T) {
			path, fixture := migrationFixturePath(t, source)
			target := currentSchema()
			step := target.migrations[7]
			target.migrations[7] = schemaMigration{baseline: step.baseline, apply: func(ctx context.Context, tx *sql.Tx) error {
				if err := step.apply(ctx, tx); err != nil {
					return err
				}
				return errors.New("injected archive step failure")
			}}
			if _, err := open(t.Context(), path, testOptions(), target); err == nil {
				t.Fatal("failed archive step committed")
			}
			frozen := frozenSchema6()
			if source == 7 {
				frozen = frozenSchema7()
			}
			s, err := open(t.Context(), path, testOptions(), frozen)
			requireOK(t, err)
			assertMigrationRecords(t, s, fixture)
			requireOK(t, checkLayout(t.Context(), s.readers, frozen.baseline))
			version, _, err := s.StateMetadata(t.Context())
			requireOK(t, err)
			if version != source {
				t.Fatal("failed chain changed the source schema", source, version)
			}
			requireOK(t, s.Close())
		})
	}
}
