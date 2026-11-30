package main

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/oberthci/oberth/internal/logcontract"
	"github.com/oberthci/oberth/internal/reponame"
)

type stateInventory struct {
	root       *os.Root
	database   string
	executable string
	remaining  int
	seen       map[[2]uint64]bool
	out        logcontract.StateStorage
}

// Only metadata is inspected. No state, Git or credential contents are read.
func stateStorageUsage(ctx context.Context, database, executable string) (logcontract.StateStorage, error) {
	s := stateInventory{database: filepath.Base(database), executable: executable, remaining: 1_000_000, seen: map[[2]uint64]bool{}, out: logcontract.StateStorage{Complete: true, BudgetBytes: 4 << 30}}
	if database == "" {
		s.out.Complete = false
		return s.out, nil
	}
	root, err := os.OpenRoot(filepath.Dir(database))
	if err != nil {
		return s.out, err
	}
	defer func() { _ = root.Close() }()
	s.root = root
	if _, err := root.Lstat(s.database); err != nil {
		s.out.Complete = false
	}
	err = s.walk(ctx, ".", 0)
	for _, size := range []logcontract.StorageBytes{s.out.Database, s.out.WAL, s.out.Git, s.out.Other} {
		s.out.LogicalBytes += size.Logical
		s.out.AllocatedBytes += size.Allocated
	}
	if s.out.Complete && err == nil {
		s.out.BudgetHeadroomBytes = new(max(int64(0), s.out.BudgetBytes-max(s.out.LogicalBytes, s.out.AllocatedBytes)))
	}
	return s.out, err
}

func (s *stateInventory) walk(ctx context.Context, name string, depth int) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if depth > 32 || s.remaining <= 0 {
		s.out.Complete = false
		return nil
	}
	info, err := s.root.Lstat(name)
	if err != nil {
		s.out.Complete = false
		s.out.UnknownEntries++
		return nil
	}
	s.remaining--
	if name == "logs" && info.IsDir() {
		return nil
	}
	if !s.account(name, info) || !info.IsDir() {
		return nil
	}
	dir, err := s.root.Open(name)
	if err != nil {
		s.out.Complete = false
		return nil
	}
	defer func() { _ = dir.Close() }()
	opened, err := dir.Stat()
	if err != nil || !os.SameFile(info, opened) {
		s.out.Complete = false
		return nil
	}
	return s.entries(ctx, dir, name, depth)
}

func (s *stateInventory) entries(ctx context.Context, dir *os.File, name string, depth int) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		entries, readErr := dir.ReadDir(128)
		for _, entry := range entries {
			if s.remaining <= 0 {
				s.out.Complete = false
				return nil
			}
			if err := s.walk(ctx, filepath.Join(name, entry.Name()), depth+1); err != nil {
				return err
			}
		}
		if errors.Is(readErr, io.EOF) {
			return nil
		}
		if readErr != nil {
			s.out.Complete = false
			return nil
		}
	}
}

func (s *stateInventory) account(name string, info os.FileInfo) bool {
	size, known := logcontract.FileStorage(info)
	s.out.Complete = s.out.Complete && known
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		s.out.Complete = false
		return false
	}
	id := [2]uint64{uint64(stat.Dev), uint64(stat.Ino)}
	if s.seen[id] {
		s.out.Complete = false
		return false
	}
	s.seen[id] = true
	if !info.Mode().IsRegular() && !info.IsDir() && !s.productSymlink(name, info.Mode()) {
		s.out.Complete = false
		s.out.UnknownEntries++
	}
	to := &s.out.Other
	switch {
	case name == s.database:
		to = &s.out.Database
	case name == s.database+"-wal":
		to = &s.out.WAL
	case name == "git" || strings.HasPrefix(name, "git"+string(filepath.Separator)):
		to = &s.out.Git
	}
	to.Logical += size.Logical
	to.Allocated += size.Allocated
	return true
}

func (s *stateInventory) productSymlink(name string, mode os.FileMode) bool {
	if mode&os.ModeSymlink == 0 || s.executable == "" {
		return false
	}
	if name != filepath.Join("runtime", "git-ssh") {
		parts := strings.Split(filepath.ToSlash(name), "/")
		if len(parts) != 6 || parts[0] != "git" || parts[4] != "hooks" ||
			(parts[5] != "pre-receive" && parts[5] != "reference-transaction") || !strings.HasSuffix(parts[3], ".git") {
			return false
		}
		if _, err := reponame.ParseRepository(strings.Join(parts[1:3], "/") + "/" + strings.TrimSuffix(parts[3], ".git")); err != nil {
			return false
		}
	}
	// Read only the link text. The executable and its contents are never inspected.
	target, err := s.root.Readlink(name)
	return err == nil && target == s.executable
}
