package store

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func migrationCoverage(target schemaDefinition) error {
	if target.number < 23 || len(target.migrations) != 1 {
		return fmt.Errorf("schema %d requires every migration from schema 22", target.number)
	}
	for number := target.number - 1; number < target.number; number++ {
		step, ok := target.migrations[number]
		if !ok || step.apply == nil || step.baseline == "" {
			return fmt.Errorf("schema %d requires a %d to %d step", target.number, number, number+1)
		}
	}
	return nil
}

// Invoked by the release guard, including when the schema number alone changes.
func TestMigrationReleaseCoverage(t *testing.T) {
	target := currentSchema()
	requireOK(t, migrationCoverage(target))
	requireOK(t, verifyFixtureSources(t.Context(), "testdata/migrations"))
	// Pin the retained step and the actual previous release independently.
	for number := target.number - 1; number <= target.number; number++ {
		path, fixture := migrationFixturePath(t, number)
		s, err := Open(t.Context(), path, testOptions())
		requireOK(t, err)
		assertMigrationRecords(t, s, fixture)
		requireOK(t, s.Close())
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
