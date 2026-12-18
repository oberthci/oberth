package store

import (
	"database/sql/driver"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"modernc.org/sqlite"
)

func TestStoreDurableSync(t *testing.T) {
	if constructor := os.Getenv("OBERTH_STORE_SYNC_CONSTRUCTOR"); constructor != "" {
		checkStoreDurableSync(t, constructor)
		return
	}
	t.Parallel()
	// The driver's switch is process-wide. Each constructor starts with it
	// disabled, independently of other stores and parallel package tests.
	binary, err := os.Executable()
	requireOK(t, err)
	for _, constructor := range []string{"create", "open"} {
		t.Run(constructor, func(t *testing.T) {
			cmd := exec.CommandContext(t.Context(), binary, "-test.run=^TestStoreDurableSync$", "-test.v")
			cmd.Env = append(os.Environ(), "OBERTH_STORE_SYNC_CONSTRUCTOR="+constructor)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("%s: %v\n%s", constructor, err, out)
			}
		})
	}
}

func checkStoreDurableSync(t *testing.T, constructor string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "state.db")
	options := DefaultOptions(func() time.Time { return time.Unix(1, 0).UTC() })
	if constructor == "open" {
		seed, err := Create(t.Context(), path, options)
		requireOK(t, err)
		requireOK(t, seed.Close())
	}
	_, err := sqlite.Fdatasync(false)
	if runtime.GOOS == "linux" {
		requireOK(t, err)
	}
	want := true
	if errors.Is(err, sqlite.ErrFdatasyncUnavailable) {
		want = false
	} else {
		requireOK(t, err)
	}
	var s *Store
	if constructor == "create" {
		s, err = Create(t.Context(), path, options)
	} else {
		s, err = Open(t.Context(), path, options)
	}
	requireOK(t, err)
	t.Cleanup(func() { requireOK(t, s.Close()) })
	if got := sqlite.FdatasyncEnabled(); got != want {
		t.Fatalf("fdatasync enabled = %t, want %t; constructor did not select durable data sync", got, want)
	}
	assertConnectionSettings(t, s)
	// DSN settings must also apply when the pool replaces its writer.
	connection, err := s.writer.Conn(t.Context())
	requireOK(t, err)
	err = connection.Raw(func(any) error { return driver.ErrBadConn })
	if !errors.Is(err, driver.ErrBadConn) {
		t.Fatal("discard writer", err)
	}
	assertConnectionSettings(t, s)
}
