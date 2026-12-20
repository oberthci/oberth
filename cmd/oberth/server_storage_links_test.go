package main

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/oberthci/oberth/internal/logcontract"
	"github.com/oberthci/oberth/internal/runlog"
	"github.com/oberthci/oberth/internal/store"
	"github.com/oberthci/oberth/internal/testwait"
)

func TestLogStoragePreviewFreshProductLinks(t *testing.T) {
	a, _ := statePreviewWithShim(t)
	for range 2 {
		preview, err := a.logStoragePreview(t.Context())
		storageUsageOK(t, err)
		checkCompleteState(t, preview.State)
	}
}

func TestLogStoragePreviewBoundProductLinks(t *testing.T) {
	a, root := statePreviewWithShim(t)
	for i := range 10 {
		repo := fmt.Sprintf("origin/team/widget-%d", i)
		for _, hook := range []string{"pre-receive", "reference-transaction"} {
			link := filepath.Join(root, "git", repo+".git", "hooks", hook)
			storageUsageOK(t, os.MkdirAll(filepath.Dir(link), 0700))
			storageUsageOK(t, os.Symlink(a.owner.platform.executable, link))
		}
	}
	for range 2 {
		preview, err := a.logStoragePreview(t.Context())
		storageUsageOK(t, err)
		checkCompleteState(t, preview.State)
	}
}

func TestLogUsageStateProductNamedFIFO(t *testing.T) {
	root := t.TempDir()
	database := filepath.Join(root, "state.db")
	storageUsageOK(t, os.WriteFile(database, nil, 0600))
	storageUsageOK(t, os.Mkdir(filepath.Join(root, "runtime"), 0700))
	link := filepath.Join(root, "runtime", "git-ssh")
	storageUsageOK(t, syscall.Mkfifo(link, 0600))
	out, err := stateStorageUsage(t.Context(), database, filepath.Join(t.TempDir(), "oberth"))
	if err != nil || out.Complete || out.UnknownEntries != 1 || out.BudgetHeadroomBytes != nil {
		t.Fatal("product-named special file granted headroom", out, err)
	}
}

func statePreviewWithShim(t *testing.T) (serverAdministration, string) {
	t.Helper()
	root := t.TempDir()
	c := testComposition(t)
	c.config.DatabaseFile = filepath.Join(root, "state.db")
	db, err := openDefaultFixtureStore(t, c.config.DatabaseFile, store.DefaultOptions(c.clock.Now))
	storageUsageOK(t, err)
	t.Cleanup(func() { storageUsageOK(t, db.Close()) })
	c.store = db
	c.logs, err = runlog.Open(t.Context(), filepath.Join(root, "logs"), 4096)
	storageUsageOK(t, err)
	t.Cleanup(func() { storageUsageOK(t, c.logs.Close()) })
	executable, err := os.Executable()
	storageUsageOK(t, err)
	o := &serverOwners{c: c, platform: serverPlatform{executable: executable}}
	storageUsageOK(t, os.MkdirAll(o.runtimeDirectory(), 0700))
	storageUsageOK(t, installGitShim(filepath.Join(o.runtimeDirectory(), "git-ssh"), executable))
	return serverAdministration{o}, root
}

func checkCompleteState(t *testing.T, out *logcontract.StateStorage) {
	t.Helper()
	if out == nil || !out.Complete || out.UnknownEntries != 0 || out.BudgetHeadroomBytes == nil {
		t.Fatal("state inventory withheld headroom", out)
	}
	want := max(int64(0), out.BudgetBytes-max(out.LogicalBytes, out.AllocatedBytes))
	if *out.BudgetHeadroomBytes != want {
		t.Fatal("state inventory mischarged headroom", out)
	}
}

func TestLogUsageStateForeignLinks(t *testing.T) {
	for _, name := range []string{
		"foreign",
		"runtime/foreign",
		"nested/runtime/git-ssh",
		"git/origin/team/widget.git/hooks/post-receive",
		"git/origin/team/widget/hooks/pre-receive",
		"git/origin/team/nested/widget.git/hooks/pre-receive",
		"scratch/git/origin/team/widget.git/hooks/pre-receive",
		"git/global/team/widget.git/hooks/pre-receive",
		"git/origin/team!/widget.git/hooks/pre-receive",
		"git/origin/team/widget.git.git/hooks/pre-receive",
	} {
		t.Run(name, func(t *testing.T) {
			executable := filepath.Join(t.TempDir(), "oberth")
			storageUsageOK(t, testwait.WriteExecutable(executable, make([]byte, 1<<20), 0700))
			checkUnknownStateLink(t, name, executable, executable)
		})
	}
}

func TestLogUsageStateUnexpectedLinkTargets(t *testing.T) {
	for _, name := range []string{
		"runtime/git-ssh",
		"git/origin/team/widget.git/hooks/pre-receive",
		"git/origin/team/widget.git/hooks/reference-transaction",
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			executable := filepath.Join(dir, "oberth")
			storageUsageOK(t, testwait.WriteExecutable(executable, make([]byte, 1<<20), 0700))
			alias := filepath.Join(dir, "alias")
			storageUsageOK(t, os.Symlink(executable, alias))
			for _, target := range []string{alias, dir, filepath.Join(dir, "missing"), filepath.Base(name)} {
				t.Run(filepath.Base(target), func(t *testing.T) {
					checkUnknownStateLink(t, name, executable, target)
				})
			}
		})
	}
}

func checkUnknownStateLink(t *testing.T, name, executable, target string) {
	t.Helper()
	root := t.TempDir()
	database := filepath.Join(root, "state.db")
	storageUsageOK(t, os.WriteFile(database, nil, 0600))
	link := filepath.Join(root, name)
	storageUsageOK(t, os.MkdirAll(filepath.Dir(link), 0700))
	storageUsageOK(t, os.Symlink(target, link))
	out, err := stateStorageUsage(t.Context(), database, executable)
	if err != nil || out.Complete || out.UnknownEntries != 1 || out.BudgetHeadroomBytes != nil || out.LogicalBytes >= 1<<20 {
		t.Fatal("foreign link followed or granted headroom", out, err)
	}
	storageUsageOK(t, os.Remove(link))
	out, err = stateStorageUsage(t.Context(), database, executable)
	storageUsageOK(t, err)
	checkCompleteState(t, &out)
}

func TestLogUsageStateProductLinkBytes(t *testing.T) {
	for _, name := range []string{"runtime/git-ssh", "git/origin/team/widget.git/hooks/pre-receive", "git/origin/team/widget.git/hooks/reference-transaction"} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			database := filepath.Join(root, "state.db")
			storageUsageOK(t, os.WriteFile(database, nil, 0600))
			link := filepath.Join(root, name)
			parent := filepath.Dir(link)
			storageUsageOK(t, os.MkdirAll(parent, 0700))
			// A missing target must still be counted without inspecting the target.
			executable := filepath.Join(t.TempDir(), "missing-oberth")
			before, err := stateStorageUsage(t.Context(), database, executable)
			storageUsageOK(t, err)
			parentBefore := stateFileBytes(t, parent)
			storageUsageOK(t, os.Symlink(executable, link))
			after, err := stateStorageUsage(t.Context(), database, executable)
			storageUsageOK(t, err)
			checkCompleteState(t, &after)
			bytes, parentAfter := stateFileBytes(t, link), stateFileBytes(t, parent)
			want := logcontract.StorageBytes{Logical: bytes.Logical + parentAfter.Logical - parentBefore.Logical, Allocated: bytes.Allocated + parentAfter.Allocated - parentBefore.Allocated}
			got := logcontract.StorageBytes{Logical: after.LogicalBytes - before.LogicalBytes, Allocated: after.AllocatedBytes - before.AllocatedBytes}
			if got != want {
				t.Fatal("inventory did not charge the link's own bytes", got, want)
			}
			if name == "runtime/git-ssh" && after.Git != before.Git || name != "runtime/git-ssh" && after.Other != before.Other {
				t.Fatal("link bytes charged to the wrong category", before, after)
			}
		})
	}
}
