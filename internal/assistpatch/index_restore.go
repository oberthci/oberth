package assistpatch

import (
	"bytes"
	"context"
	"crypto/rand"
	"io"
	"os"
	"path/filepath"
	"syscall"

	"github.com/oberthci/oberth/internal/sourcecontract"
)

// GitIndex retains the delivered index in owner memory, outside authored writes.
// Its bytes are opaque: Git alone interprets the index format and extensions.
type GitIndex struct {
	data    []byte
	present bool
	Digest  string
}

// SaveGitIndex reads the delivered index once at hold entry, or records absence.
func SaveGitIndex(ctx context.Context, root string) (*GitIndex, error) {
	saved := &GitIndex{}
	git, err := openGitDirectory(root)
	if err != nil || git == nil {
		return saved, err
	}
	defer git.Close()
	f, err := git.OpenFile("index", os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if os.IsNotExist(err) {
		return saved, nil
	}
	if err != nil {
		return nil, Unavailable()
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > 64<<20 {
		return nil, Unavailable()
	}
	saved.data, err = io.ReadAll(&contextReader{ctx: ctx, r: io.LimitReader(f, (64<<20)+1)})
	if err != nil || len(saved.data) > 64<<20 {
		return nil, Unavailable()
	}
	saved.present, saved.Digest = true, sourcecontract.Digest(saved.data)
	return saved, nil
}

// Restore atomically replaces the index after all authored processes have stopped.
// RemoveAll and Rename operate on the names themselves, never a symlink target.
func (s *GitIndex) Restore(ctx context.Context, root string) error {
	if s == nil || ctx.Err() != nil {
		return Unavailable()
	}
	git, err := openGitDirectory(root)
	if err != nil {
		return err
	}
	if git == nil {
		if s.present {
			return Unavailable()
		}
		return nil
	}
	defer git.Close()
	if err := git.RemoveAll("index.lock"); err != nil {
		return Unavailable()
	}
	if !s.present {
		return git.RemoveAll("index")
	}
	return restoreIndexBytes(ctx, git, s.data)
}

func restoreIndexBytes(ctx context.Context, git *os.Root, data []byte) error {
	name := ".oberth-index-" + rand.Text()
	f, err := git.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return Unavailable()
	}
	defer func() { _ = git.Remove(name) }()
	_, writeErr := io.Copy(f, &contextReader{ctx: ctx, r: bytes.NewReader(data)})
	syncErr := f.Sync()
	closeErr := f.Close()
	if writeErr != nil || syncErr != nil || closeErr != nil {
		return Unavailable()
	}
	if err := removeIndexDirectory(git); err != nil {
		return Unavailable()
	}
	if err := git.Rename(name, "index"); err != nil {
		return Unavailable()
	}
	return nil
}

func removeIndexDirectory(git *os.Root) error {
	info, err := git.Lstat("index")
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if info.IsDir() {
		return git.RemoveAll("index")
	}
	return nil
}

func openGitDirectory(root string) (*os.Root, error) {
	path := filepath.Join(root, ".git")
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil || !info.IsDir() {
		return nil, Unavailable()
	}
	git, err := os.OpenRoot(path)
	if err != nil {
		return nil, Unavailable()
	}
	opened, err := git.Stat(".")
	if err != nil || !os.SameFile(info, opened) {
		_ = git.Close()
		return nil, Unavailable()
	}
	return git, nil
}
