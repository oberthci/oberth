package sourceplugin

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/argoproj/argo-workflows/v4/util/logging"
	nativeplugin "github.com/argoproj/argo-workflows/v4/workflow/artifacts/plugin"
)

func TestReviewPluginRestartsWithCrashedSocket(t *testing.T) {
	dir, err := os.MkdirTemp("", "rv-socket-")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "socket")
	defer os.Remove(dir)
	defer os.Remove(path)
	stale, err := net.ListenUnix("unix", &net.UnixAddr{Net: "unix", Name: path})
	if err != nil {
		t.Fatal(err)
	}
	// A process exit closes its listener but retains the filesystem socket.
	stale.SetUnlinkOnClose(false)
	if err = stale.Close(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- Serve(ctx, path, &Client{}) }()
	nativeContext := logging.WithLogger(ctx, logging.NewTestLogger(logging.Error, logging.Text))
	// Startup and the native gRPC handshake share the Go test's deadline.
	connectionTimeout := time.Duration(1<<63 - 1)
	if deadline, ok := t.Deadline(); ok {
		connectionTimeout = time.Until(deadline) //nolint:forbidigo // Native I/O follows the real test deadline.
	}
	driver, driverErr := nativeplugin.NewDriver(nativeContext, "oberth", path, connectionTimeout)
	if driver != nil {
		_ = driver.Close()
	}
	cancel()
	serveErr := <-done
	if serveErr != nil || driverErr != nil {
		t.Fatalf("plugin cannot restart with prior socket: Serve=%v Argo=%v", serveErr, driverErr)
	}
}
