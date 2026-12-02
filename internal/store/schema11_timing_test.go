package store

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"testing"

	"github.com/oberthci/oberth/internal/publicerr"
)

func TestSchema10To11TimingPreservesHistory(t *testing.T) {
	path, fixture := migrationFixturePath(t, 10)
	s, err := Open(t.Context(), path, testOptions())
	requireOK(t, err)
	defer func() { requireOK(t, s.Close()) }()
	assertMigrationRecords(t, s, fixture)
	number, _, err := s.StateMetadata(t.Context())
	requireOK(t, err)
	var count int
	requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT count(*) FROM native_timing`).Scan(&count))
	if number != 11 || count != 0 {
		t.Fatal("timing migration changed the version or invented receipts", number, count)
	}
	requireOK(t, checkLayout(t.Context(), s.readers, baseline10+nativeTimingSchema))
}

func TestSchema11TimingMigrationRollback(t *testing.T) {
	path, fixture := migrationFixturePath(t, 10)
	target := currentSchema()
	step := target.migrations[10]
	target.migrations[10] = schemaMigration{baseline: step.baseline, apply: func(ctx context.Context, tx *sql.Tx) error {
		if err := step.apply(ctx, tx); err != nil {
			return err
		}
		return errors.New("timing migration refused")
	}}
	if _, err := open(t.Context(), path, testOptions(), target); err == nil {
		t.Fatal("failed timing migration committed")
	}
	s, err := open(t.Context(), path, testOptions(), frozenSchema10())
	requireOK(t, err)
	defer func() { requireOK(t, s.Close()) }()
	assertMigrationRecords(t, s, fixture)
	requireOK(t, checkLayout(t.Context(), s.readers, baseline10))
	number, _, err := s.StateMetadata(t.Context())
	requireOK(t, err)
	if number != 10 {
		t.Fatal("failed migration advanced the source schema", number)
	}
}

func TestSchema11RefusesEveryOlderReader(t *testing.T) {
	path, _ := migrationFixturePath(t, 10)
	s, err := Open(t.Context(), path, testOptions())
	requireOK(t, err)
	requireOK(t, s.Close())
	before, err := os.ReadFile(path)
	requireOK(t, err)
	for number := 6; number < 11; number++ {
		t.Run(fmt.Sprint(number), func(t *testing.T) {
			layout, err := currentSchema().layout(number)
			requireOK(t, err)
			_, err = open(t.Context(), path, testOptions(), schemaDefinition{number: number, baseline: layout})
			requireCode(t, err, publicerr.SchemaRefused)
			after, err := os.ReadFile(path)
			requireOK(t, err)
			if !bytes.Equal(before, after) {
				t.Fatal("older reader changed schema 11 on refusal")
			}
		})
	}
}
