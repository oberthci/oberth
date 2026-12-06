package store

import (
	"math"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"golang.org/x/sys/unix"
)

func TestSQLiteTempDirectoryFollowsEngineOrder(t *testing.T) {
	preferred, fallback := t.TempDir(), t.TempDir()
	missing := filepath.Join(t.TempDir(), "missing")
	file := filepath.Join(t.TempDir(), "file")
	requireOK(t, os.WriteFile(file, nil, 0600))
	inaccessible := t.TempDir()
	requireOK(t, os.Chmod(inaccessible, 0400))
	t.Cleanup(func() { requireOK(t, os.Chmod(inaccessible, 0700)) })
	for _, tc := range []struct{ name, preferred, fallback, want string }{
		{"preferred", preferred, fallback, preferred},
		{"tmpdir", "", fallback, fallback},
		{"missing-preferred", missing, fallback, fallback},
		{"file-preferred", file, fallback, fallback},
		{"unsearchable-preferred", inaccessible, fallback, fallback},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.preferred == inaccessible && unix.Access(inaccessible, unix.W_OK|unix.X_OK) == nil {
				t.Skip("current user can access the restricted directory")
			}
			t.Setenv("SQLITE_TMPDIR", tc.preferred)
			t.Setenv("TMPDIR", tc.fallback)
			got, err := sqliteTempDirectory()
			requireOK(t, err)
			if got != tc.want {
				t.Fatalf("SQLite temp directory = %q; want %q", got, tc.want)
			}
		})
	}
}

func TestSQLiteTempDirectoryPrefersFirstUnixDefault(t *testing.T) {
	if unix.Access("/var/tmp", unix.W_OK|unix.X_OK) != nil {
		t.Skip("first SQLite Unix default is not writable")
	}
	t.Setenv("SQLITE_TMPDIR", filepath.Join(t.TempDir(), "missing"))
	t.Setenv("TMPDIR", filepath.Join(t.TempDir(), "missing"))
	got, err := sqliteTempDirectory()
	requireOK(t, err)
	if got != "/var/tmp" {
		t.Fatalf("SQLite default = %q; want /var/tmp", got)
	}
}

func TestPayloadVacuumSkipsInvalidConfiguredDirectory(t *testing.T) {
	path, _ := migrationFixturePath(t, 17)
	missing := filepath.Join(t.TempDir(), "missing")
	temporary := t.TempDir()
	t.Setenv("SQLITE_TMPDIR", missing)
	t.Setenv("TMPDIR", temporary)
	db := pool(path, "rw", testOptions(), 1)
	defer func() { requireOK(t, db.Close()) }()
	var checked []string
	requireOK(t, vacuumPayloads(t.Context(), db, func(directory string) (int64, error) {
		checked = append(checked, directory)
		return math.MaxInt64, nil
	}))
	if !slices.Contains(checked, temporary) || slices.Contains(checked, missing) {
		t.Fatal("space check did not follow SQLite fallback", checked)
	}
}

func TestVacuumSpaceIncludesWalAndLogHeadroom(t *testing.T) {
	for _, tc := range []struct {
		size   int64
		shared bool
		want   int64
	}{
		{1 << 20, true, 3 << 20}, {1 << 20, false, 2 << 20},
		{64 << 20, true, 137573171}, {64 << 20, false, 70464307},
	} {
		if got := vacuumSpaceNeeded(tc.size, tc.shared); got != tc.want {
			t.Fatalf("size=%d shared=%v: required=%d; want=%d", tc.size, tc.shared, got, tc.want)
		}
	}
	// Even the smallest supported SQLite pages need 24 WAL-frame header bytes each.
	size := int64(64 << 20)
	headers := (size / 512) * 24
	if vacuumSpaceNeeded(size, true) < 2*size+headers {
		t.Fatal("headroom does not cover WAL frames")
	}
}

func TestVacuumSameFilesystem(t *testing.T) {
	first, second := t.TempDir(), t.TempDir()
	same, err := sameFilesystem(first, second)
	requireOK(t, err)
	if !same {
		t.Fatal("directories on one temporary volume were treated as separate")
	}
	_, err = sameFilesystem(first, filepath.Join(second, "missing"))
	if err == nil {
		t.Fatal("unmeasurable filesystem identity accepted")
	}
}
