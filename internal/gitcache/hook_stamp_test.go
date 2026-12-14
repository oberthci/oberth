package gitcache

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/gitport"
	"github.com/oberthci/oberth/internal/testwait"
)

func TestHookIdentityDetectsSameSizeEditWithRestoredMtime(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "hook")
	if err := testwait.WriteExecutable(path, []byte("#!/bin/sh\nexit 0\n"), 0700); err != nil {
		t.Fatal(err)
	}
	h := &trustedHook{}
	if err := h.check(path); err != nil {
		t.Fatal(err)
	}
	stamp := h.info.ModTime()
	if err := testwait.WriteExecutable(path, []byte("#!/bin/sh\nexit 1\n"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	if err := h.check(path); err == nil {
		t.Fatal("same-size hook edit with restored mtime passed identity check")
	}
}

func TestHookIdentityDetectsCopyOverWithMatchingMetadata(t *testing.T) {
	t.Parallel()
	for _, replace := range []bool{false, true} {
		t.Run(map[bool]string{false: "same-inode", true: "replacement-inode"}[replace], func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "hook")
			if err := testwait.WriteExecutable(path, []byte("#!/bin/sh\nexit 0\n"), 0700); err != nil {
				t.Fatal(err)
			}
			h := &trustedHook{}
			if err := h.check(path); err != nil {
				t.Fatal(err)
			}
			stamp := h.info.ModTime()
			copyHookFile(t, path, []byte("#!/bin/sh\nexit 1\n"), replace)
			if err := os.Chtimes(path, stamp, stamp); err != nil {
				t.Fatal(err)
			}
			info, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			if info.Size() != h.info.Size() || !info.ModTime().Equal(stamp) || os.SameFile(info, h.info) == replace {
				t.Fatal("copy did not preserve the intended size, mtime and inode behavior")
			}
			// Model a filesystem returning indistinguishable metadata, including
			// ctime and inode, on every platform. Keep the original trusted digest.
			h.info = info
			err = h.check(path)
			var unavailable *gitport.UnavailableError
			if !errors.As(err, &unavailable) {
				t.Fatal("copy-over with matching metadata passed identity check", err)
			}
		})
	}
}

func copyHookFile(t *testing.T, path string, body []byte, replace bool) {
	t.Helper()
	source := path + ".copy"
	if err := testwait.WriteExecutable(source, body, 0700); err != nil {
		t.Fatal(err)
	}
	if replace {
		if err := os.Rename(source, path); err != nil {
			t.Fatal(err)
		}
		return
	}
	if err := testwait.WriteExecutable(path, body, 0700); err != nil {
		t.Fatal(err)
	}
}

func TestHookIdentityUnchangedContent(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "hook")
	body := []byte("#!/bin/sh\nexit 0\n")
	if err := testwait.WriteExecutable(path, body, 0700); err != nil {
		t.Fatal(err)
	}
	h := &trustedHook{}
	if err := h.check(path); err != nil {
		t.Fatal(err)
	}
	for _, replace := range []bool{false, true} {
		stamp := h.info.ModTime()
		copyHookFile(t, path, body, replace)
		if err := os.Chtimes(path, stamp, stamp); err != nil {
			t.Fatal(err)
		}
		if err := h.check(path); err != nil {
			t.Fatal("unchanged restored hook refused", err)
		}
		if err := h.check(path); err != nil {
			t.Fatal("unchanged hook refused", err)
		}
	}
	stamp := h.info.ModTime().Add(time.Second)
	if err := os.Chtimes(path, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	if err := h.check(path); err != nil {
		t.Fatal("same bytes with a new mtime refused", err)
	}
}

func BenchmarkReceiveHookIdentity(b *testing.B) {
	path := filepath.Join(b.TempDir(), "hook")
	if err := testwait.WriteExecutable(path, make([]byte, 123<<20), 0700); err != nil {
		b.Fatal(err)
	}
	c := &Cache{config: Config{HookBinary: path}}
	if err := c.loadHookIdentity(); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.SetBytes(123 << 20)
	for b.Loop() {
		if err := c.checkHook(); err != nil {
			b.Fatal(err)
		}
	}
}
