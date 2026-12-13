package sourceplugin

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"sync"
)

type socketOps struct {
	listen  func(context.Context, string) (*net.UnixListener, error)
	chmod   func(string, os.FileMode) error
	publish func(string, string) error
	remove  func(string) error
	stat    func(string) (os.FileInfo, error)
}

func nativeSocketOps() socketOps {
	return socketOps{listen: func(ctx context.Context, path string) (*net.UnixListener, error) {
		var config net.ListenConfig
		listener, err := config.Listen(ctx, "unix", path)
		if err != nil {
			return nil, err
		}
		return listener.(*net.UnixListener), nil
	}, chmod: os.Chmod, publish: os.Link, remove: os.Remove, stat: os.Lstat}
}

// A private staging directory also prevents connections queued before chmod.
// Link publishes the already-private inode without replacing an existing socket.
func openSocket(ctx context.Context, path string, ops socketOps) (net.Listener, error) {
	if !validSocketPath(path) {
		return nil, failure(reasonSocket)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	if err := reclaimSocket(path, ops); err != nil {
		return nil, err
	}
	directory, err := os.MkdirTemp(filepath.Dir(path), ".s-")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.Remove(directory) }()
	temporary := filepath.Join(directory, "s")
	defer func() { _ = os.Remove(temporary) }()
	listener, err := prepareSocket(ctx, temporary, ops)
	if err != nil {
		return nil, err
	}
	published := false
	defer func() {
		if !published {
			_ = listener.Close()
		}
	}()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := ops.publish(temporary, path); err != nil {
		return nil, err
	}
	listener.path = path
	if err := ops.remove(temporary); err != nil {
		return nil, err
	}
	if err := ops.remove(directory); err != nil {
		return nil, err
	}
	published = true
	return listener, nil
}

// Argo gives this plugin container exclusive ownership of the socket directory, so an existing socket owned by its effective UID is its crashed predecessor.
func reclaimSocket(path string, ops socketOps) error {
	info, err := ops.stat(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSocket == 0 || !socketOwnedByCurrentUser(info) {
		return failure(reasonSocket)
	}
	return ops.remove(path)
}

func validSocketPath(path string) bool {
	return filepath.IsAbs(path) && filepath.Clean(path) == path && socketPathFits(path)
}

func prepareSocket(ctx context.Context, path string, ops socketOps) (*publishedSocket, error) {
	listener, err := bindSocket(ctx, path, ops)
	if err != nil {
		return nil, err
	}
	listener.SetUnlinkOnClose(false)
	prepared := false
	defer func() {
		if !prepared {
			_ = listener.Close()
		}
	}()
	if err := ops.chmod(path, 0600); err != nil {
		return nil, err
	}
	info, err := os.Lstat(path)
	if err != nil || info.Mode() != os.ModeSocket|0600 {
		return nil, failure(reasonSocket)
	}
	prepared = true
	return &publishedSocket{UnixListener: listener, identity: info}, nil
}

// A directory fd keeps Linux bind names within sockaddr_un even when the final
// path's parent is too long to append a private staging directory and basename.
func bindSocket(ctx context.Context, path string, ops socketOps) (*net.UnixListener, error) {
	if runtime.GOOS != "linux" || socketPathFits(path) {
		return ops.listen(ctx, path)
	}
	directory, err := os.Open(filepath.Dir(path))
	if err != nil {
		return nil, err
	}
	defer directory.Close()
	short := "/proc/self/fd/" + strconv.FormatUint(uint64(directory.Fd()), 10) + "/" + filepath.Base(path)
	return ops.listen(ctx, short)
}

type publishedSocket struct {
	*net.UnixListener
	path     string
	identity os.FileInfo
	once     sync.Once
	err      error
}

func (s *publishedSocket) Close() error {
	s.once.Do(func() {
		s.err = s.UnixListener.Close()
		// Closing an old listener must not remove a replacement at the same path.
		if info, err := os.Lstat(s.path); err == nil && os.SameFile(info, s.identity) {
			if err := os.Remove(s.path); s.err == nil {
				s.err = err
			}
		}
	})
	return s.err
}
