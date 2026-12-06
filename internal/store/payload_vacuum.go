package store

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

func vacuumPayloads(ctx context.Context, db *sql.DB, free func(string) (int64, error)) error {
	compacted, path, err := vacuumDatabase(ctx, db)
	if err != nil {
		return err
	}
	temporary, err := sqliteTempDirectory()
	if err != nil {
		return err
	}
	directory := filepath.Dir(path)
	shared, err := sameFilesystem(directory, temporary)
	if err != nil {
		return databaseError(err)
	}
	needed := vacuumSpaceNeeded(compacted, shared)
	for _, location := range []string{directory, temporary} {
		available, err := free(location)
		if err != nil {
			return databaseError(err)
		}
		if available < needed {
			return measuredRefusal(migrationSpace, fmt.Sprintf("VACUUM in %s: available %d bytes; required %d bytes.", location, available, needed))
		}
	}
	_, err = db.ExecContext(ctx, `VACUUM`)
	return databaseError(err)
}

func vacuumDatabase(ctx context.Context, db *sql.DB) (int64, string, error) {
	var pages, unused, pageSize int64
	for _, query := range []struct {
		sql   string
		value *int64
	}{
		{"PRAGMA page_count", &pages}, {"PRAGMA freelist_count", &unused}, {"PRAGMA page_size", &pageSize},
	} {
		if err := db.QueryRowContext(ctx, query.sql).Scan(query.value); err != nil {
			return 0, "", databaseError(err)
		}
	}
	var seq int
	var name, path string
	if err := db.QueryRowContext(ctx, "PRAGMA database_list").Scan(&seq, &name, &path); err != nil {
		return 0, "", databaseError(err)
	}
	return (pages - unused) * pageSize, path, nil
}

// SQLite skips candidates that are not existing, writable, searchable directories.
// Keep its Unix order, including defaults that precede Go's os.TempDir fallback.
func sqliteTempDirectory() (string, error) {
	for _, path := range []string{os.Getenv("SQLITE_TMPDIR"), os.Getenv("TMPDIR"), "/var/tmp", "/usr/tmp", "/tmp", "."} {
		info, err := os.Stat(path)
		if err == nil && info.IsDir() && unix.Access(path, unix.W_OK|unix.X_OK) == nil {
			return path, nil
		}
	}
	return "", databaseError(os.ErrNotExist)
}

func sameFilesystem(first, second string) (bool, error) {
	var left, right unix.Stat_t
	if err := unix.Stat(first, &left); err != nil {
		return false, err
	}
	if err := unix.Stat(second, &right); err != nil {
		return false, err
	}
	return left.Dev == right.Dev, nil
}

func vacuumSpaceNeeded(compacted int64, shared bool) int64 {
	// At least 1 MiB or 5% of live pages covers WAL frame headers (24 bytes per
	// page, at most 4.7% for 512-byte pages) and leaves modest room for shared logs.
	margin := max(int64(1<<20), compacted/20)
	copies := int64(1)
	if shared {
		copies = 2
	} // Temporary copy plus rebuilt database/WAL on one volume.
	return copies*compacted + margin
}
