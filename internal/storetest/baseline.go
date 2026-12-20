package storetest

import (
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

// NewBaseline returns a private database path on each call.
// The builder runs once and must close the database before it returns.
func NewBaseline(build func(*testing.T, string)) func(*testing.T) string {
	var mu sync.Mutex
	var image []byte
	return func(t *testing.T) string {
		t.Helper()
		path := filepath.Join(t.TempDir(), "state.sqlite")
		mu.Lock()
		defer mu.Unlock()
		if image == nil {
			build(t, path)
			image = closedDatabaseImage(t, path)
			return path
		}
		if err := os.WriteFile(path, image, 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
}

func closedDatabaseImage(t *testing.T, path string) []byte {
	t.Helper()
	info, err := os.Stat(path + "-wal")
	switch {
	case err == nil && info.Size() != 0:
		t.Fatal("fixture database has uncheckpointed writes")
	case err != nil && !errors.Is(err, os.ErrNotExist):
		t.Fatal(err)
	}
	image, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return image
}
