//go:build unix

package sourceplugin

import (
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
)

func TestSocketUnixPathLengthBoundaries(t *testing.T) {
	for _, extra := range []int{0, 1} {
		t.Run(string(rune('0'+extra)), func(t *testing.T) { checkSocketPathLength(t, extra) })
	}
}

func checkSocketPathLength(t *testing.T, extra int) {
	t.Helper()
	dir := socketTestDirectory(t)
	maximum := len(syscall.RawSockaddrUnix{}.Path) - 1
	path := filepath.Join(dir, strings.Repeat("s", maximum-len(dir)-1+extra))
	listener, err := openSocket(t.Context(), path, nativeSocketOps())
	if extra > 0 {
		if err == nil {
			_ = listener.Close()
			t.Fatal("oversized final socket path accepted")
		}
	} else {
		if err != nil {
			t.Fatal("maximum final socket path refused", err)
		}
		assertSocketDialAndClose(t, path, listener)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 0 {
		t.Fatal("path boundary left socket names", entries, err)
	}
}

func TestSocketLongParentDoesNotOverflowLinuxBindName(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux directory-fd bind path")
	}
	dir := socketTestDirectory(t)
	maximum := len(syscall.RawSockaddrUnix{}.Path) - 1
	parent := filepath.Join(dir, strings.Repeat("d", maximum-len(dir)-3))
	if err := os.Mkdir(parent, 0700); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := os.Remove(parent); err != nil {
			t.Error(err)
		}
	}()
	path := filepath.Join(parent, "s")
	listener, err := openSocket(t.Context(), path, nativeSocketOps())
	if err != nil {
		t.Fatal("private staging overflowed an otherwise valid path", err)
	}
	assertSocketDialAndClose(t, path, listener)
	entries, err := os.ReadDir(parent)
	if err != nil || len(entries) != 0 {
		t.Fatal("long bind path retained temporary names", entries, err)
	}
}

func assertSocketDialAndClose(t *testing.T, path string, listener net.Listener) {
	t.Helper()
	connection, err := net.DialUnix("unix", nil, &net.UnixAddr{Net: "unix", Name: path})
	if err != nil {
		_ = listener.Close()
		t.Fatal("final socket is not reachable", err)
	}
	if err := connection.Close(); err != nil {
		t.Error(err)
	}
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
}

type socketOwnerInfo struct {
	os.FileInfo
	metadata syscall.Stat_t
}

func (info socketOwnerInfo) Sys() any { return &info.metadata }

func TestSocketRefusesForeignOwnedSocket(t *testing.T) {
	path := filepath.Join(socketTestDirectory(t), "source.sock")
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Net: "unix", Name: path})
	if err != nil {
		t.Fatal(err)
	}
	listener.SetUnlinkOnClose(false)
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Remove(path) }()
	before, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	ops := nativeSocketOps()
	ops.stat = func(name string) (os.FileInfo, error) {
		info, err := os.Lstat(name)
		if err != nil {
			return nil, err
		}
		metadata := *info.Sys().(*syscall.Stat_t)
		metadata.Uid = uint32(os.Geteuid()) + 1
		return socketOwnerInfo{FileInfo: info, metadata: metadata}, nil
	}
	if replacement, err := openSocket(t.Context(), path, ops); err == nil {
		_ = replacement.Close()
		t.Fatal("foreign owned socket was reclaimed")
	}
	after, err := os.Lstat(path)
	if err != nil || !os.SameFile(before, after) {
		t.Fatal("foreign owned socket was changed", err)
	}
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil || len(entries) != 1 {
		t.Fatal("foreign refusal left staging names", entries, err)
	}
}
