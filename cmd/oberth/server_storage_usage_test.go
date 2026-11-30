package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/logcontract"
)

func TestLogUsageBudgetStateAndWAL(t *testing.T) {
	root, database := seedStateUsage(t)
	before, err := os.ReadDir(root)
	storageUsageOK(t, err)
	out, err := stateStorageUsage(t.Context(), database, "")
	if err != nil || !out.Complete || out.Database.Logical != 8<<20 || out.Database.Allocated != 0 || out.WAL.Logical != 4096 || out.WAL.Allocated != 4096 {
		t.Fatal("sparse database or WAL mischarged", out, err)
	}
	checkStateCategories(t, out, root)
	after, err := os.ReadDir(root)
	if err != nil || len(before) != len(after) {
		t.Fatal("inventory mutated state", err)
	}
}

func seedStateUsage(t *testing.T) (string, string) {
	t.Helper()
	root := t.TempDir()
	database := filepath.Join(root, "state.sqlite")
	file, err := os.Create(database)
	storageUsageOK(t, err)
	storageUsageOK(t, file.Truncate(8<<20))
	storageUsageOK(t, file.Close())
	for _, dir := range []string{"git", "logs"} {
		storageUsageOK(t, os.Mkdir(filepath.Join(root, dir), 0700))
	}
	for _, name := range []string{"state.sqlite-wal", "git/pack", "logs/run.log", "retained"} {
		storageUsageOK(t, os.WriteFile(filepath.Join(root, name), make([]byte, 4096), 0600))
	}
	return root, database
}

func storageUsageOK(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func checkStateCategories(t *testing.T, out logcontract.StateStorage, root string) {
	t.Helper()
	gitDir := stateFileBytes(t, filepath.Join(root, "git"))
	if out.Git.Logical != gitDir.Logical+4096 || out.Git.Allocated != gitDir.Allocated+4096 {
		t.Fatal("Git allocation missing", out)
	}
	rootDir := stateFileBytes(t, root)
	if out.Other.Logical != rootDir.Logical+4096 || out.Other.Allocated != rootDir.Allocated+4096 {
		t.Fatal("logs counted in state or other state lost", out)
	}
	if out.BudgetHeadroomBytes == nil || *out.BudgetHeadroomBytes != out.BudgetBytes-max(out.LogicalBytes, out.AllocatedBytes) {
		t.Fatal("state headroom mischarged", out)
	}
}

func TestLogUsageStateHardlinksAndDepth(t *testing.T) {
	root := t.TempDir()
	database := filepath.Join(root, "state.sqlite")
	storageUsageOK(t, os.WriteFile(database, make([]byte, 4096), 0600))
	storageUsageOK(t, os.Link(database, filepath.Join(root, "alias")))
	out, err := stateStorageUsage(t.Context(), database, "")
	if err != nil || out.Complete || out.BudgetHeadroomBytes != nil || out.LogicalBytes != stateFileBytes(t, root).Logical+4096 {
		t.Fatal("linked state was counted twice or granted headroom", out, err)
	}
	deep := filepath.Join(root, strings.Repeat("child/", 34))
	storageUsageOK(t, os.MkdirAll(deep, 0700))
	storageUsageOK(t, os.WriteFile(filepath.Join(deep, "unseen"), make([]byte, 1<<20), 0600))
	out, err = stateStorageUsage(t.Context(), database, "")
	if err != nil || out.Complete || out.LogicalBytes >= 1<<20 || out.BudgetHeadroomBytes != nil {
		t.Fatal("depth limit was ignored", out, err)
	}
}

func stateFileBytes(t *testing.T, name string) logcontract.StorageBytes {
	t.Helper()
	info, err := os.Lstat(name)
	if err != nil {
		t.Fatal(err)
	}
	size, known := logcontract.FileStorage(info)
	if !known {
		t.Fatal("allocation unavailable")
	}
	return size
}

func TestLogUsageStateUnknownAndBounded(t *testing.T) {
	root := t.TempDir()
	database := filepath.Join(root, "state.sqlite")
	if err := os.WriteFile(database, nil, 0600); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "outside")
	if err := os.WriteFile(outside, make([]byte, 1<<20), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "unknown")); err != nil {
		t.Fatal(err)
	}
	out, err := stateStorageUsage(t.Context(), database, "")
	if err != nil || out.Complete || out.UnknownEntries != 1 || out.BudgetHeadroomBytes != nil || out.LogicalBytes >= 1<<20 {
		t.Fatal("unknown link followed or granted headroom", out, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := stateStorageUsage(ctx, database, ""); !errors.Is(err, context.Canceled) {
		t.Fatal("state inventory ignored cancellation", err)
	}
	checkStateTraversalBound(t, root)
}

func checkStateTraversalBound(t *testing.T, root string) {
	t.Helper()
	for _, remaining := range []int{0, 1} {
		r, err := os.OpenRoot(root)
		if err != nil {
			t.Fatal(err)
		}
		scan := stateInventory{root: r, database: "state.sqlite", remaining: remaining, seen: map[[2]uint64]bool{}, out: logcontract.StateStorage{Complete: true}}
		if err := scan.walk(t.Context(), ".", 0); err != nil || scan.out.Complete {
			t.Fatal("exhausted traversal claimed completeness", scan.out, err)
		}
		if err := r.Close(); err != nil {
			t.Fatal(err)
		}
	}
}
