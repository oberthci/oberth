package testwait

import (
	"os"
	"testing"
)

// ShortTempDir keeps browser Unix sockets within the platform's path limit,
// independently of the enclosing gate's build scratch and the test name.
func ShortTempDir(t *testing.T) string {
	t.Helper()
	directory, err := os.MkdirTemp("/tmp", "ob-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(directory); err != nil {
			t.Error(err)
		}
	})
	return directory
}
