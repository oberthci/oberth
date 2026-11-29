package store

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
)

func TestArchiveSchema8ProcessDeath(t *testing.T) {
	if path := os.Getenv("OBERTH_ARCHIVE_MIGRATION_DB"); path != "" {
		archiveMigrationExit(t, path)
		return
	}
	for point := range 9 {
		t.Run(strconv.Itoa(point), func(t *testing.T) {
			path, fixture := migrationFixturePath(t, 7)
			command := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestArchiveSchema8ProcessDeath$", "-test.timeout=30s")
			command.Env = append(os.Environ(), "OBERTH_ARCHIVE_MIGRATION_DB="+path, "OBERTH_ARCHIVE_MIGRATION_POINT="+strconv.Itoa(point))
			body, err := command.CombinedOutput()
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != 91 {
				t.Fatal("migration child missed the process-death boundary", point, err, string(body))
			}
			if point < 8 {
				s, err := open(t.Context(), path, testOptions(), frozenSchema7())
				requireOK(t, err)
				assertMigrationRecords(t, s, fixture)
				requireOK(t, checkLayout(t.Context(), s.readers, baseline7))
				requireOK(t, s.Close())
			}
			s, err := Open(t.Context(), path, testOptions())
			requireOK(t, err)
			assertMigrationRecords(t, s, fixture)
			requireOK(t, s.Close())
			assertSchema7RefusesArchiveDatabase(t, path)
		})
	}
}

func archiveMigrationExit(t *testing.T, path string) {
	t.Helper()
	point, err := strconv.Atoi(os.Getenv("OBERTH_ARCHIVE_MIGRATION_POINT"))
	requireOK(t, err)
	db := pool(path, "rw", testOptions(), 1)
	tx, err := db.BeginTx(context.Background(), nil)
	requireOK(t, err)
	if point < 7 {
		for i, statement := range strings.Split(strings.TrimSpace(archiveMigration), ";") {
			if strings.TrimSpace(statement) == "" {
				continue
			}
			_, err := tx.ExecContext(context.Background(), statement)
			requireOK(t, err)
			if i == point {
				os.Exit(91)
			}
		}
	}
	requireOK(t, applyMigration(context.Background(), tx, 7, currentSchema().migrations[7]))
	if point == 8 {
		requireOK(t, tx.Commit())
	}
	os.Exit(91)
}
