package store

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func migrationCoverage(target schemaDefinition) error {
	if target.number < 23 || len(target.migrations) != target.number-22 {
		return fmt.Errorf("schema %d requires every migration from schema 22", target.number)
	}
	for number := 22; number < target.number; number++ {
		step, ok := target.migrations[number]
		if !ok || step.apply == nil || step.baseline == "" {
			return fmt.Errorf("schema %d requires a %d to %d step", target.number, number, number+1)
		}
	}
	return nil
}

// Required by the store test lane, including when the schema number alone changes.
func TestMigrationReleaseCoverage(t *testing.T) {
	target := currentSchema()
	requireOK(t, migrationCoverage(target))
	requireOK(t, verifyFixtureSources(t.Context(), "testdata/migrations"))
	// Pin the retained step and the actual previous release independently.
	for number := 22; number < target.number; number++ {
		path, fixture := migrationFixturePath(t, number)
		source := pool(path, "ro", testOptions(), 1)
		var key string
		requireOK(t, source.QueryRowContext(t.Context(), `SELECT ssh_key_fingerprint FROM repositories WHERE id=?`, fixture.Repository.ID).Scan(&key))
		requireOK(t, source.Close())
		if key == "" {
			t.Fatal("fixture has no recorded repository key")
		}
		s, err := Open(t.Context(), path, testOptions())
		requireOK(t, err)
		assertMigrationRecords(t, s, fixture)
		var preserved string
		requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT ssh_key_fingerprint FROM repositories WHERE id=?`, fixture.Repository.ID).Scan(&preserved))
		if preserved != key {
			t.Fatal("migration changed the recorded repository key")
		}
		if number == 22 {
			assertCopiedStoreLayout(t, s)
		}
		requireOK(t, s.Close())
	}
}

func assertCopiedStoreLayout(t *testing.T, migrated *Store) {
	t.Helper()
	copy := testStore(t)
	want, err := schemaObjects(t.Context(), migrated.readers)
	requireOK(t, err)
	got, err := schemaObjects(t.Context(), copy.readers)
	requireOK(t, err)
	if got != want {
		t.Fatal("copied store differs from a full migration")
	}
}

func TestMigrationCoverageRefusesMissingStepsAndFixtures(t *testing.T) {
	target := currentSchema()
	requireOK(t, migrationCoverage(target))
	delete(target.migrations, Schema-1)
	if migrationCoverage(target) == nil {
		t.Fatal("schema increase has no step")
	}
	target.migrations[Schema-1] = schemaMigration{}
	if migrationCoverage(target) == nil {
		t.Fatal("empty step accepted")
	}
	directory := t.TempDir()
	if _, _, err := readMigrationFixture(directory, 22); err == nil {
		t.Fatal("missing fixture accepted")
	}
	metadata, err := os.ReadFile("testdata/migrations/schema22.json")
	requireOK(t, err)
	requireOK(t, os.WriteFile(filepath.Join(directory, "schema22.json"), metadata, 0600))
	if _, _, err := readMigrationFixture(directory, 22); err == nil {
		t.Fatal("metadata without previous-code database accepted")
	}
}
