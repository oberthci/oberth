package sourceplugin

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"testing"
)

func socketTestDirectory(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "socket-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Remove(dir); err != nil {
			t.Error(err)
		}
	})
	return dir
}

func TestSocketFinalNameAppearsOnlyWithPrivateMode(t *testing.T) {
	dir := socketTestDirectory(t)
	path := filepath.Join(dir, "source.sock")
	if err := os.Chmod(dir, 0777); err != nil {
		t.Fatal(err)
	}
	published := false
	ops := observedSocketOps(t, path, &published)
	listener, err := openSocket(t.Context(), path, ops)
	if err != nil {
		t.Fatal(err)
	}
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	if !published {
		t.Error("socket was not published atomically")
	}
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatal("listener close retained the final socket", err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 0 {
		t.Fatal("temporary socket names retained", entries, err)
	}
}

func TestSocketFailureCleansEveryTemporaryName(t *testing.T) {
	for _, stage := range []string{"listen", "stat", "chmod", "mode", "missing", "publish", "unlink", "rmdir", "cancel"} {
		t.Run(stage, func(t *testing.T) { checkSocketFailure(t, stage) })
	}
}

func checkSocketFailure(t *testing.T, stage string) {
	t.Helper()
	dir := socketTestDirectory(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	failure := socketFailureOps(stage, cancel)
	if listener, err := openSocket(ctx, filepath.Join(dir, "source.sock"), failure.ops); err == nil {
		_ = listener.Close()
		t.Fatal("failed preparation published a socket")
	}
	if failure.bound != nil && !errors.Is(failure.bound.Close(), net.ErrClosed) {
		t.Error("failed preparation retained its listener")
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 0 {
		t.Fatal("failed preparation retained temporary names", entries, err)
	}
}

func TestSocketRefusesFileDirectoryAndSymlink(t *testing.T) {
	for _, kind := range []string{"file", "directory", "symlink"} {
		t.Run(kind, func(t *testing.T) {
			checkExistingSocket(t, kind)
		})
	}
}

func TestSocketClosePreservesReplacement(t *testing.T) {
	path := filepath.Join(socketTestDirectory(t), "source.sock")
	listener, err := openSocket(t.Context(), path, nativeSocketOps())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Remove(path) }()
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("replacement"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if err != nil || string(got) != "replacement" {
		t.Fatal("closing listener removed replacement", err)
	}
}

func observedSocketOps(t *testing.T, path string, published *bool) socketOps {
	t.Helper()
	ops := nativeSocketOps()
	listen := ops.listen
	ops.listen = func(ctx context.Context, temporary string) (*net.UnixListener, error) {
		parent, err := os.Stat(filepath.Dir(temporary))
		if err != nil || parent.Mode().Perm() != 0700 {
			t.Error("unprepared socket directory is not private", err)
		}
		listener, err := listen(ctx, temporary)
		if err == nil {
			err = os.Chmod(temporary, 0777)
		}
		return listener, err
	}
	chmod := ops.chmod
	ops.chmod = func(temporary string, mode os.FileMode) error {
		// Deterministically pause startup after bind, before permissions narrow.
		if info, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Errorf("final name visible before chmod: %v %v", info, err)
		}
		return chmod(temporary, mode)
	}
	publish := ops.publish
	ops.publish = func(temporary, final string) error {
		info, err := os.Stat(temporary)
		if err != nil || info.Mode().Perm() != 0600 {
			t.Error("publication preceded private mode", err)
		}
		if err := publish(temporary, final); err != nil {
			return err
		}
		info, err = os.Stat(final)
		if err != nil || info.Mode().Perm() != 0600 {
			t.Error("published socket not private", err)
		}
		*published = true
		return nil
	}
	return ops
}

func checkExistingSocket(t *testing.T, kind string) {
	t.Helper()
	path := filepath.Join(socketTestDirectory(t), "source.sock")
	installSocketRefusalEntry(t, path, kind)

	defer func() { _ = os.Remove(path) }()
	before, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	if listener, err := openSocket(t.Context(), path, nativeSocketOps()); err == nil {
		_ = listener.Close()
		t.Fatal("existing entry was replaced")
	}
	after, err := os.Lstat(path)
	if err != nil || !os.SameFile(before, after) {
		t.Fatal("existing entry was changed", err)
	}
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil || len(entries) != 1 {
		t.Fatal("failed publication retained staging names", entries, err)
	}
}

func TestSocketNormalStopRemovesEndpoint(t *testing.T) {
	path := filepath.Join(socketTestDirectory(t), "source.sock")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- Serve(ctx, path, &Client{}) }()
	waitForSocket(t, path)
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatal("normal stop left the endpoint", err)
	}
}

func installSocketRefusalEntry(t *testing.T, path, kind string) {
	t.Helper()
	switch kind {
	case "file":
		if err := os.WriteFile(path, []byte("existing"), 0600); err != nil {
			t.Fatal(err)
		}
	case "directory":
		if err := os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
	case "symlink":
		if err := os.Symlink("untouched-target", path); err != nil {
			t.Fatal(err)
		}
	}

}

type socketFailureCase struct {
	ops   socketOps
	bound *net.UnixListener
}

func socketFailureOps(stage string, cancel context.CancelFunc) *socketFailureCase {
	failure := &socketFailureCase{ops: nativeSocketOps()}
	listen := failure.ops.listen
	failure.ops.listen = func(ctx context.Context, path string) (*net.UnixListener, error) {
		if stage == "listen" {
			return nil, os.ErrPermission
		}
		var err error
		failure.bound, err = listen(ctx, path)
		return failure.bound, err
	}
	failSocketStage(&failure.ops, stage, cancel)
	return failure
}

func failSocketStage(ops *socketOps, stage string, cancel context.CancelFunc) {
	switch stage {
	case "stat":
		ops.stat = func(string) (os.FileInfo, error) { return nil, os.ErrPermission }
	case "chmod":
		ops.chmod = func(string, os.FileMode) error { return os.ErrPermission }
	case "mode":
		ops.chmod = func(path string, _ os.FileMode) error { return os.Chmod(path, 0644) }
	case "missing":
		ops.chmod = func(path string, _ os.FileMode) error { return os.Remove(path) }
	case "publish":
		ops.publish = func(string, string) error { return os.ErrPermission }
	case "unlink", "rmdir":
		ops.remove = func(path string) error {
			if (stage == "unlink") == (filepath.Base(path) == "s") {
				return os.ErrPermission
			}
			return os.Remove(path)
		}
	case "cancel":
		ops.chmod = func(path string, mode os.FileMode) error { cancel(); return os.Chmod(path, mode) }
	}

}
