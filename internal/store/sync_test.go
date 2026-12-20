package store

import (
	"database/sql/driver"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"sync"
	"testing"
	"time"

	"modernc.org/sqlite"
)

// syncChild runs test in a fresh test process: the driver's fdatasync switch
// is process-wide, so each check starts before any store was opened.
func syncChild(t *testing.T, test, mode, path string) {
	t.Helper()
	binary, err := os.Executable()
	requireOK(t, err)
	cmd := exec.CommandContext(t.Context(), binary, "-test.run=^"+test+"$", "-test.v")
	cmd.Env = append(os.Environ(), "OBERTH_STORE_SYNC_MODE="+mode, "OBERTH_STORE_SYNC_PATH="+path)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%s: %v\n%s", mode, err, out)
	}
}

func syncOptions() Options {
	return DefaultOptions(func() time.Time { return time.Unix(1, 0).UTC() })
}

// wantFdatasync reports whether stores select fdatasync on this platform.
func wantFdatasync(t *testing.T) bool {
	t.Helper()
	_, err := sqlite.Fdatasync(false)
	if errors.Is(err, sqlite.ErrFdatasyncUnavailable) && runtime.GOOS != "linux" {
		return false
	}
	requireOK(t, err)
	return true
}

func TestStoreDurableSync(t *testing.T) {
	if mode := os.Getenv("OBERTH_STORE_SYNC_MODE"); mode != "" {
		checkStoreDurableSync(t, mode, os.Getenv("OBERTH_STORE_SYNC_PATH"))
		return
	}
	t.Parallel()
	for _, constructor := range []string{"create", "open"} {
		t.Run(constructor, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "state.db")
			if constructor == "open" {
				seed, err := Create(t.Context(), path, syncOptions())
				requireOK(t, err)
				requireOK(t, seed.Close())
			}
			syncChild(t, "TestStoreDurableSync", constructor, path)
		})
	}
}

func checkStoreDurableSync(t *testing.T, constructor, path string) {
	t.Helper()
	want := wantFdatasync(t)
	var s *Store
	var err error
	if constructor == "create" {
		s, err = Create(t.Context(), path, syncOptions())
	} else {
		s, err = Open(t.Context(), path, syncOptions())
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

// Stores switch the process-wide fdatasync setting at the first open only.
// Concurrent opens while other stores are live leave it alone, so a later
// open neither repeats the switch nor overrides the process's setting.
func TestConcurrentStoreOpensSwitchSyncOnce(t *testing.T) {
	if os.Getenv("OBERTH_STORE_SYNC_MODE") == "concurrent" {
		checkConcurrentStoreOpens(t, os.Getenv("OBERTH_STORE_SYNC_PATH"))
		return
	}
	t.Parallel()
	syncChild(t, "TestConcurrentStoreOpensSwitchSyncOnce", "concurrent", t.TempDir())
}

func checkConcurrentStoreOpens(t *testing.T, dir string) {
	t.Helper()
	want := wantFdatasync(t)
	const stores = 16
	open := func(set string) []*Store {
		opened := make([]*Store, stores)
		var wg sync.WaitGroup
		for i := range opened {
			wg.Go(func() {
				s, err := Create(t.Context(), filepath.Join(dir, set+strconv.Itoa(i)+".db"), syncOptions())
				if err != nil {
					t.Error(err)
					return
				}
				opened[i] = s
			})
		}
		wg.Wait()
		if t.Failed() {
			t.FailNow()
		}
		return opened
	}
	first := open("first")
	if got := sqlite.FdatasyncEnabled(); got != want {
		t.Fatalf("fdatasync enabled after first opens = %t, want %t", got, want)
	}
	// Every first store stays open while the second set opens.
	_, err := sqlite.Fdatasync(false)
	if want {
		requireOK(t, err)
	}
	second := open("second")
	if sqlite.FdatasyncEnabled() {
		t.Fatal("a later store open switched the process-wide fdatasync setting again")
	}
	for _, s := range append(first, second...) {
		requireOK(t, s.Close())
	}
}
