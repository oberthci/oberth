package testwait

import (
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestShortTempDirKeepsBrowserSocketsUsable(t *testing.T) {
	long := filepath.Join(t.TempDir(), strings.Repeat("scratch", 20))
	if err := os.MkdirAll(long, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", long)
	directory := ShortTempDir(t)
	listener, err := net.Listen("unix", filepath.Join(directory, "browser.sock"))
	if err != nil {
		t.Fatal("browser socket inherited the long build scratch path", err)
	}
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
}
